"""Validate GitHub Actions CI workflow contracts without third-party YAML parsers."""

from __future__ import annotations

import argparse
import re
from dataclasses import dataclass
from pathlib import Path

USES_LINE = re.compile(r"^\s*(?:-\s*)?uses:\s*(.+?)\s*$")
PINNED_ACTION = re.compile(r"^[A-Za-z0-9_.-]+/[A-Za-z0-9_./-]+@[0-9a-f]{40}$")
JOB_HEADER = re.compile(r"^  ([a-z0-9][a-z0-9_-]*):\s*$")
JOB_PERMISSIONS = re.compile(r"^\s{4}permissions:\s*$", re.MULTILINE)
WRITE_PERMISSION = re.compile(r"^\s*[a-z-]+:\s*write\b", re.MULTILINE)

CHECKOUT_REF_EXPR = "ref: ${{ github.event.pull_request.head.sha || github.sha }}"

REQUIRED_GIO_APT_PACKAGES: tuple[str, ...] = (
    "gcc",
    "pkg-config",
    "libegl-dev",
    "libgles-dev",
    "libvulkan-dev",
    "libwayland-dev",
    "libx11-dev",
    "libx11-xcb-dev",
    "libxkbcommon-dev",
    "libxkbcommon-x11-dev",
    "libxcursor-dev",
    "libxfixes-dev",
)

OBSOLETE_APT_PACKAGES: tuple[str, ...] = (
    "libegl1-mesa-dev",
    "libgles2-mesa-dev",
)


class WorkflowContractError(ValueError):
    """A GitHub Actions workflow violates repository security or parity contracts."""


@dataclass(frozen=True)
class ParsedWorkflow:
    source: str
    raw_text: str
    jobs: dict[str, str]
    uses_refs: tuple[str, ...]


def strip_inline_comment(value: str) -> str:
    cleaned = value.split("#", maxsplit=1)[0].strip()
    if len(cleaned) >= 2 and cleaned[0] == cleaned[-1] and cleaned[0] in {'"', "'"}:
        return cleaned[1:-1].strip()
    return cleaned


def parse_workflow_text(text: str, source: str) -> ParsedWorkflow:
    lines = text.splitlines()
    in_jobs = False
    current_job: str | None = None
    job_lines: dict[str, list[str]] = {}
    uses_refs: list[str] = []

    for line_number, line in enumerate(lines, start=1):
        stripped = line.strip()
        if not stripped or stripped.startswith("#"):
            if in_jobs and current_job is not None:
                job_lines[current_job].append(line)
            continue

        if not line.startswith(" ") and stripped == "jobs:":
            in_jobs = True
            current_job = None
            continue
        if not line.startswith(" ") and in_jobs:
            in_jobs = False
            current_job = None

        if in_jobs:
            match = JOB_HEADER.match(line)
            if match is not None:
                job_id = match.group(1)
                if job_id in job_lines:
                    raise WorkflowContractError(
                        f"{source}:{line_number}: duplicate job '{job_id}'"
                    )
                current_job = job_id
                job_lines[job_id] = [line]
            elif current_job is not None:
                job_lines[current_job].append(line)

        uses_match = USES_LINE.match(line)
        if uses_match is not None:
            ref = strip_inline_comment(uses_match.group(1))
            if not PINNED_ACTION.fullmatch(ref):
                raise WorkflowContractError(
                    f"{source}:{line_number}: unpinned GitHub Action '{ref}' "
                    "(must pin a full 40-character lowercase hex commit SHA)"
                )
            uses_refs.append(ref)

    if not job_lines:
        raise WorkflowContractError(f"{source}: no jobs declared")

    jobs = {
        job_id: "\n".join(block).rstrip() + "\n" for job_id, block in job_lines.items()
    }
    return ParsedWorkflow(
        source=source,
        raw_text=text,
        jobs=jobs,
        uses_refs=tuple(uses_refs),
    )


def validate_common_workflow_guards(workflow: ParsedWorkflow) -> None:
    text = workflow.raw_text
    if "permissions:\n  contents: read" not in text:
        raise WorkflowContractError(
            f"{workflow.source}: missing least-privilege 'permissions: contents: read'"
        )
    if WRITE_PERMISSION.search(text) is not None:
        raise WorkflowContractError(
            f"{workflow.source}: write token permissions are forbidden"
        )
    if "cancel-in-progress: true" not in text:
        raise WorkflowContractError(
            f"{workflow.source}: missing concurrency 'cancel-in-progress: true'"
        )
    if (
        "pull_request:" not in text
        or "push:\n    branches: [main]" not in text
        or "workflow_dispatch:" not in text
    ):
        raise WorkflowContractError(
            f"{workflow.source}: must trigger on pull_request, push (branches: [main]),"
            " and workflow_dispatch"
        )

    for job_id, block in workflow.jobs.items():
        if JOB_PERMISSIONS.search(block) is not None:
            raise WorkflowContractError(
                f"{workflow.source} ({job_id}): job-level 'permissions:' "
                "overrides are forbidden"
            )
        if "runs-on: ubuntu-24.04" not in block:
            raise WorkflowContractError(
                f"{workflow.source} ({job_id}): must pin 'runs-on: ubuntu-24.04'"
            )
        if "timeout-minutes:" not in block:
            raise WorkflowContractError(
                f"{workflow.source} ({job_id}): missing 'timeout-minutes:' bound"
            )
        checkout_count = block.count("uses: actions/checkout@")
        if checkout_count < 1:
            raise WorkflowContractError(
                f"{workflow.source} ({job_id}): missing 'actions/checkout' step"
            )
        if block.count("persist-credentials: false") < checkout_count:
            raise WorkflowContractError(
                f"{workflow.source} ({job_id}): every checkout step must set "
                "'persist-credentials: false'"
            )
        if block.count(CHECKOUT_REF_EXPR) < checkout_count:
            raise WorkflowContractError(
                f"{workflow.source} ({job_id}): every checkout step must pin "
                f"'{CHECKOUT_REF_EXPR}'"
            )
        if (
            "EXPECTED_COMMIT: ${{ github.event.pull_request.head.sha || github.sha }}"
            not in block
            or 'test "$(git rev-parse HEAD)" = "$EXPECTED_COMMIT"' not in block
        ):
            raise WorkflowContractError(
                f"{workflow.source} ({job_id}): missing SHA-256 checked-out "
                "revision verification step"
            )


def validate_extended_ci_workflow(
    active: ParsedWorkflow, extended: ParsedWorkflow
) -> None:
    validate_common_workflow_guards(active)
    validate_common_workflow_guards(extended)

    if "spec-contracts" not in active.jobs or "spec-contracts" not in extended.jobs:
        raise WorkflowContractError(
            "Both active and extended workflows must define 'spec-contracts'"
        )
    if active.jobs["spec-contracts"] != extended.jobs["spec-contracts"]:
        raise WorkflowContractError(
            f"{extended.source}: 'spec-contracts' job drifted from {active.source}"
        )

    if "go-test-race" not in extended.jobs:
        raise WorkflowContractError(f"{extended.source}: missing 'go-test-race' job")
    go_block = extended.jobs["go-test-race"]
    for obsolete in OBSOLETE_APT_PACKAGES:
        if obsolete in go_block:
            raise WorkflowContractError(
                f"{extended.source} (go-test-race): uses obsolete transitional "
                f"package '{obsolete}'"
            )
    for pkg in REQUIRED_GIO_APT_PACKAGES:
        if not re.search(rf"(?<![\w-]){re.escape(pkg)}(?![\w-])", go_block):
            raise WorkflowContractError(
                f"{extended.source} (go-test-race): missing Gio/CGO Linux "
                f"package '{pkg}'"
            )
    for required_cmd in (
        'CGO_ENABLED: "1"',
        "go-version-file: go.mod",
        "go mod verify",
        "go test -count=1 -race ./...",
        "./cmd/agenda ./cmd/agenda-tui ./cmd/agenda-gui",
    ):
        if required_cmd not in go_block:
            raise WorkflowContractError(
                f"{extended.source} (go-test-race): missing '{required_cmd}'"
            )

    if "web-test-and-build" not in extended.jobs:
        raise WorkflowContractError(
            f"{extended.source}: missing 'web-test-and-build' job"
        )
    web_block = extended.jobs["web-test-and-build"]
    for required_web in (
        "working-directory: web",
        "npm install --no-audit --no-fund",
        "npm test && npm run build",
    ):
        if required_web not in web_block:
            raise WorkflowContractError(
                f"{extended.source} (web-test-and-build): missing '{required_web}'"
            )


def run_counterexample_suite(active_text: str, extended_text: str) -> None:
    active = parse_workflow_text(active_text, ".github/workflows/specs.yml")

    # Counterexample 1: floating action tag must be rejected.
    unpinned = extended_text.replace(
        "actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5",
        "actions/setup-go@v7",
    )
    try:
        parse_workflow_text(unpinned, "counterexample-unpinned.yml")
    except WorkflowContractError:
        pass
    else:
        raise WorkflowContractError(
            "Self-test failed: unpinned GitHub Action tag passed validation"
        )

    # Counterexample 2: missing libxfixes-dev must be rejected.
    missing_xfixes = extended_text.replace("            libxfixes-dev\n", "")
    parsed_missing_xfixes = parse_workflow_text(
        missing_xfixes, "counterexample-missing-xfixes.yml"
    )
    try:
        validate_extended_ci_workflow(active, parsed_missing_xfixes)
    except WorkflowContractError:
        pass
    else:
        raise WorkflowContractError(
            "Self-test failed: missing libxfixes-dev passed validation"
        )

    # Counterexample 3: missing persist-credentials: false on any checkout step fails.
    leaky_creds = extended_text.replace("persist-credentials: false", "clean: true", 1)
    parsed_leaky_creds = parse_workflow_text(
        leaky_creds, "counterexample-persist-creds.yml"
    )
    try:
        validate_extended_ci_workflow(active, parsed_leaky_creds)
    except WorkflowContractError:
        pass
    else:
        raise WorkflowContractError(
            "Self-test failed: missing persist-credentials: false passed validation"
        )

    # Counterexample 4: job-level permissions escalation must be rejected.
    escalated_perms = extended_text.replace(
        "  go-test-race:\n",
        "  go-test-race:\n    permissions:\n      contents: write\n",
        1,
    )
    parsed_escalated = parse_workflow_text(
        escalated_perms, "counterexample-job-permissions.yml"
    )
    try:
        validate_extended_ci_workflow(active, parsed_escalated)
    except WorkflowContractError:
        pass
    else:
        raise WorkflowContractError(
            "Self-test failed: job-level permissions escalation passed validation"
        )


def check_ci_workflows(root: Path) -> tuple[int, int]:
    active_path = root / ".github" / "workflows" / "specs.yml"
    extended_path = root / "scripts" / "ci-specs-extended.yml"
    active_text = active_path.read_text(encoding="utf-8")
    extended_text = extended_path.read_text(encoding="utf-8")
    active = parse_workflow_text(
        active_text,
        active_path.relative_to(root).as_posix(),
    )
    extended = parse_workflow_text(
        extended_text,
        extended_path.relative_to(root).as_posix(),
    )
    validate_extended_ci_workflow(active, extended)
    run_counterexample_suite(active_text, extended_text)
    return len(extended.jobs), len(extended.uses_refs)


def run_self_tests(root: Path) -> None:
    active_text = (root / ".github" / "workflows" / "specs.yml").read_text(
        encoding="utf-8"
    )
    extended_text = (root / "scripts" / "ci-specs-extended.yml").read_text(
        encoding="utf-8"
    )
    run_counterexample_suite(active_text, extended_text)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--self-test", action="store_true")
    arguments = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    job_count, pin_count = check_ci_workflows(root)
    if arguments.self_test:
        run_self_tests(root)
    print(
        f"PASS: verified {job_count} CI jobs and {pin_count} immutable "
        "commit-SHA action pins across active and extended workflows."
    )


if __name__ == "__main__":
    main()
