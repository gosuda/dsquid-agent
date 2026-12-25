package support

import (
	"testing"

	"github.com/gosuda/dsquid-agent/internal/domain"
)

func TestSupportPackValidationModalityExclusionHaltAndSilentRest(t *testing.T) {
	cat := NewDefaultCatalog()

	// MND-A12: Unlicensed/unreviewed pack refused
	if err := cat.RegisterPack(Pack{ID: "pack.bad.1", Title: "Generated", Steps: []string{"Breathe"}}); domain.CodeOf(err) != domain.ErrAuthorityDenied {
		t.Fatalf("expected unreviewed pack rejected, got %v", err)
	}

	// MND-017: Unprovable environmental claim ("You are safe now") refused
	badClaim := Pack{
		ID:           "pack.bad.2",
		Version:      "1.0.0",
		Title:        "Unsafe Promise",
		Reviewer:     "Reviewer",
		RightsRecord: "CC0",
		Reviewed:     true,
		Modalities:   []Modality{ModalityVisualText},
		Steps:        []string{"Close your eyes. You are safe now."},
	}
	if err := cat.RegisterPack(badClaim); domain.CodeOf(err) != domain.ErrInvalidInput {
		t.Fatalf("expected unprovable 'You are safe now' claim rejected, got %v", err)
	}

	// MND-A13: Excluding an active modality halts owned playback immediately
	pb, err := cat.Start("sup-1", "pack.hand-warmth.v1")
	if err != nil || !pb.Active {
		t.Fatalf("expected hand-warmth started, got %+v err=%v", pb, err)
	}
	cat.SetExclusion(ModalityTouch, true)
	if cur := cat.CurrentPlayback(); cur == nil || cur.Active {
		t.Fatalf("expected playback stopped immediately upon touch exclusion, got %+v", cur)
	}

	// MND-A11: Silent rest remains available even when sensory modalities are excluded
	restPb, err := cat.Start("sup-2", "pack.silent-rest.v1")
	if err != nil || !restPb.Active {
		t.Fatalf("expected silent rest available, got %+v err=%v", restPb, err)
	}
	cat.Stop()
	if cat.CurrentPlayback().Active {
		t.Fatal("expected unconditional Stop to cancel playback")
	}
}
