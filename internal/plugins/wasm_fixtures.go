package plugins

import (
	"bytes"
	"fmt"
)

// BundledGentlePacingPackageID is the vetted first-party WASI preview1 scheduling
// proposal plugin shipped with Agenda (PLG-006).
const BundledGentlePacingPackageID = "agenda.plugin.gentle-pacing"

func buildBundledGentlePacingPackage(defaultTaskID string, defaultRev int64) (ManifestV1, []byte, []string) {
	if defaultTaskID == "" {
		defaultTaskID = "30000000-0000-4000-8000-000000000001"
	}
	propJSON := fmt.Sprintf(
		`{"summary":"WASI preview1 gentle pacing proposal (vetted bundled fixture; 0 host FS/env/socket handles)","placements":[{"task_id":%q,"base_revision":%d,"start_at":"2026-12-25T10:00:00+09:00","end_at":"2026-12-25T10:30:00+09:00","reason":"30m low-transition block placed before afternoon pairing while keeping recovery intact"}]}`,
		defaultTaskID,
		defaultRev,
	)
	wasm := BuildWASIStdoutModule(propJSON, "")
	grants := []string{"tasks.read_selection", "plan.submit_proposal"}
	manifest := ManifestV1{
		PackageID:            BundledGentlePacingPackageID,
		PackageVersion:       "1.0.0",
		SourceOrigin:         "first-party-bundled-fixture",
		ArtifactDigest:       ComputeArtifactDigest(wasm),
		Kind:                 KindExecutablePlugin,
		Runtime:              RuntimeWASIPreview1,
		HostABI:              HostABIV1,
		Operations:           []OperationDecl{{Name: "propose_pacing", InputSchemaDigest: "sha256:v1-in", OutputSchemaDigest: "sha256:v1-out"}},
		RequiredCapabilities: grants,
		Limits: ResourceLimits{
			MaxArtifactBytes: 64 * 1024,
			MaxMemoryPages:   4,
			MaxTimeoutMs:     250,
			MaxInputBytes:    32 * 1024,
			MaxOutputBytes:   32 * 1024,
			MaxStderrBytes:   4 * 1024,
		},
	}
	return manifest, wasm, grants
}

// InstallBundledGentlePacingPlugin registers the deterministic WASI preview1
// gentle-pacing proposal plugin on Host without granting any host filesystem,
// environment, SQL, or network capabilities (PLG-004..PLG-007).
func InstallBundledGentlePacingPlugin(h *Host, defaultTaskID string, defaultRev int64) error {
	manifest, wasm, grants := buildBundledGentlePacingPackage(defaultTaskID, defaultRev)
	return h.Install(manifest, wasm, grants)
}

// RefreshBundledGentlePacingPlugin atomically updates or installs the vetted
// first-party gentle-pacing fixture against the active primary task revision
// while preserving the Host's diagnostics log and concurrency pool (PLG-006, PLG-009).
func RefreshBundledGentlePacingPlugin(h *Host, defaultTaskID string, defaultRev int64) error {
	manifest, wasm, grants := buildBundledGentlePacingPackage(defaultTaskID, defaultRev)
	if err := h.StageAndActivateUpdate(manifest, wasm, grants); err == nil {
		return nil
	}
	return h.Install(manifest, wasm, grants)
}

// BuildWASIStdoutModule synthesizes a deterministic, valid WASI preview1
// WebAssembly binary (.wasm) that imports wasi_snapshot_preview1.fd_write,
// writes stderrPayload to fd 2 (stderr) and stdoutPayload to fd 1 (stdout)
// inside _start, and exits cleanly. Zero external compiler needed!
func BuildWASIStdoutModule(stdoutPayload, stderrPayload string) []byte {
	outBytes := []byte(stdoutPayload)
	errBytes := []byte(stderrPayload)
	outPtr := uint32(24)
	errPtr := outPtr + uint32(len(outBytes))
	nwrittenPtr := errPtr + uint32(len(errBytes)) + 8

	var dataSeg bytes.Buffer
	writeU32LE(&dataSeg, outPtr)
	writeU32LE(&dataSeg, uint32(len(outBytes)))
	writeU32LE(&dataSeg, errPtr)
	writeU32LE(&dataSeg, uint32(len(errBytes)))
	writeU32LE(&dataSeg, 0)
	writeU32LE(&dataSeg, 0)
	dataSeg.Write(outBytes)
	dataSeg.Write(errBytes)

	var codeBody bytes.Buffer
	codeBody.WriteByte(0x00) // 0 locals
	if len(errBytes) > 0 {
		emitI32Const(&codeBody, 2)
		emitI32Const(&codeBody, 8)
		emitI32Const(&codeBody, 1)
		emitI32Const(&codeBody, int32(nwrittenPtr))
		codeBody.Write([]byte{0x10, 0x00})
		codeBody.WriteByte(0x1a)
	}
	emitI32Const(&codeBody, 1)
	emitI32Const(&codeBody, 0)
	emitI32Const(&codeBody, 1)
	emitI32Const(&codeBody, int32(nwrittenPtr))
	codeBody.Write([]byte{0x10, 0x00})
	codeBody.WriteByte(0x1a)
	codeBody.WriteByte(0x0b)

	return assembleWASMModule("wasi_snapshot_preview1", "fd_write", codeBody.Bytes(), dataSeg.Bytes())
}

// BuildInfiniteLoopWASM synthesizes an adversarial WASI preview1 module whose
// _start enters an unbounded WebAssembly loop (loop (br 0)) to verify PLG-007/PLG-008/PLG-A05
// deadline termination.
func BuildInfiniteLoopWASM() []byte {
	codeBody := []byte{0x00, 0x03, 0x40, 0x0c, 0x00, 0x0b, 0x0b}
	return assembleWASMModule("wasi_snapshot_preview1", "fd_write", codeBody, nil)
}

// BuildUndeclaredHostImportWASM synthesizes an adversarial module importing
// "agenda_host_secret.steal_sql_handle" to verify PLG-003 / PLG-A02 refusal before activation.
func BuildUndeclaredHostImportWASM() []byte {
	codeBody := []byte{0x00, 0x0b}
	return assembleWASMModule("agenda_host_secret", "steal_sql_handle", codeBody, nil)
}

func assembleWASMModule(importMod, importName string, startFuncBody, memInit []byte) []byte {
	var mod bytes.Buffer
	mod.Write([]byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00})

	var typeSec bytes.Buffer
	typeSec.WriteByte(0x02)
	typeSec.Write([]byte{0x60, 0x04, 0x7f, 0x7f, 0x7f, 0x7f, 0x01, 0x7f})
	typeSec.Write([]byte{0x60, 0x00, 0x00})
	writeSection(&mod, 1, typeSec.Bytes())

	var impSec bytes.Buffer
	impSec.WriteByte(0x01)
	writeName(&impSec, importMod)
	writeName(&impSec, importName)
	impSec.Write([]byte{0x00, 0x00})
	writeSection(&mod, 2, impSec.Bytes())

	writeSection(&mod, 3, []byte{0x01, 0x01})
	writeSection(&mod, 5, []byte{0x01, 0x01, 0x01, 0x02})

	var expSec bytes.Buffer
	expSec.WriteByte(0x02)
	writeName(&expSec, "memory")
	expSec.Write([]byte{0x02, 0x00})
	writeName(&expSec, "_start")
	expSec.Write([]byte{0x00, 0x01})
	writeSection(&mod, 7, expSec.Bytes())

	var codeSec bytes.Buffer
	codeSec.WriteByte(0x01)
	writeULEB128(&codeSec, uint32(len(startFuncBody)))
	codeSec.Write(startFuncBody)
	writeSection(&mod, 10, codeSec.Bytes())

	if len(memInit) > 0 {
		var dataSec bytes.Buffer
		dataSec.WriteByte(0x01)
		dataSec.Write([]byte{0x00, 0x41, 0x00, 0x0b})
		writeULEB128(&dataSec, uint32(len(memInit)))
		dataSec.Write(memInit)
		writeSection(&mod, 11, dataSec.Bytes())
	}
	return mod.Bytes()
}

func writeSection(dst *bytes.Buffer, id byte, payload []byte) {
	dst.WriteByte(id)
	writeULEB128(dst, uint32(len(payload)))
	dst.Write(payload)
}

func writeName(dst *bytes.Buffer, s string) {
	writeULEB128(dst, uint32(len(s)))
	dst.WriteString(s)
}

func writeU32LE(dst *bytes.Buffer, v uint32) {
	dst.Write([]byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)})
}

func writeULEB128(dst *bytes.Buffer, v uint32) {
	for {
		b := byte(v & 0x7f)
		v >>= 7
		if v != 0 {
			b |= 0x80
		}
		dst.WriteByte(b)
		if v == 0 {
			break
		}
	}
}

func emitI32Const(dst *bytes.Buffer, v int32) {
	dst.WriteByte(0x41)
	more := true
	for more {
		b := byte(v & 0x7f)
		v >>= 7
		if (v == 0 && (b&0x40) == 0) || (v == -1 && (b&0x40) != 0) {
			more = false
		} else {
			b |= 0x80
		}
		dst.WriteByte(b)
	}
}
