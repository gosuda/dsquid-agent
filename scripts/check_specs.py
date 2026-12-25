"""Check document contracts and structural examples, never runtime behavior."""

from __future__ import annotations

import argparse
import json
import re
import sys
from collections import defaultdict
from collections.abc import Iterator
from dataclasses import dataclass
from pathlib import Path
from typing import Protocol, cast
from urllib.parse import unquote, urlsplit

from jsonschema import Draft202012Validator, FormatChecker
from jsonschema.exceptions import ValidationError

ROOT = Path(__file__).resolve().parents[1]
if str(ROOT) not in sys.path:
    sys.path.insert(0, str(ROOT))

from scripts.check_ci_workflow import (  # noqa: E402
    WorkflowContractError,
    check_ci_workflows,
)

type Json = None | bool | int | float | str | list[Json] | dict[str, Json]

PREFIXES = {
    "product": "PROD",
    "architecture": "ARC",
    "domain": "DOM",
    "protocol": "API",
    "calendar": "CAL",
    "notifications": "NOT",
    "mindful": "MND",
    "design": "UX",
    "privacy": "PRV",
    "dalgona-integration": "DAL",
    "plugins": "PLG",
}
REQUIREMENT = re.compile(r"\b(?:PROD|ARC|DOM|API|CAL|NOT|MND|UX|PRV|DAL|PLG)-\d{3}\b")
DEFINITION = re.compile(
    r"\*\*((?:PROD|ARC|DOM|API|CAL|NOT|MND|UX|PRV|DAL|PLG)-\d{3})\*\*"
)
CASE = re.compile(r"(?:PROD|ARC|DOM|API|CAL|NOT|MND|UX|PRV|DAL|PLG)-A\d{2,3}")
LINK = re.compile(r"(?<!!)\[[^\]]+\]\(([^)]+)\)")


class SpecError(ValueError):
    """A repository contract is inconsistent or cannot be checked."""


class StructuralValidator(Protocol):
    """Narrow the third-party stub's deprecated, untyped overload."""

    def iter_errors(self, instance: Json) -> Iterator[ValidationError]: ...


@dataclass(frozen=True)
class Requirement:
    identifier: str
    source: str


@dataclass(frozen=True)
class AcceptanceCase:
    identifier: str
    source: str
    requirements: tuple[str, ...]
    scenario: str
    expected_result: str


def reject_constant(value: str) -> Json:
    raise SpecError(f"Non-JSON numeric constant: {value}")


def unique_object(pairs: list[tuple[str, Json]]) -> dict[str, Json]:
    result: dict[str, Json] = {}
    for key, value in pairs:
        if key in result:
            raise SpecError(f"Duplicate JSON member: {key}")
        result[key] = value
    return result


def read_json(path: Path) -> Json:
    if path.stat().st_size > 2_000_000:
        raise SpecError(f"Specification JSON exceeds byte budget: {path.name}")
    return cast(
        Json,
        json.loads(
            path.read_text(encoding="utf-8"),
            parse_constant=reject_constant,
            object_pairs_hook=unique_object,
        ),
    )


def object_value(value: Json, context: str) -> dict[str, Json]:
    if not isinstance(value, dict):
        raise SpecError(f"{context} must be an object")
    return value


def array_value(value: Json, context: str) -> list[Json]:
    if not isinstance(value, list):
        raise SpecError(f"{context} must be an array")
    return value


def text_value(value: Json, context: str) -> str:
    if not isinstance(value, str) or not value:
        raise SpecError(f"{context} must be nonempty text")
    return value


def headings(text: str) -> set[str]:
    result: set[str] = set()
    counts: dict[str, int] = defaultdict(int)
    in_fence = False
    for line in text.splitlines():
        if line.startswith("```"):
            in_fence = not in_fence
        if in_fence or not line.startswith("#"):
            continue
        heading = re.sub(r"^#+\s+", "", line).strip().lower()
        slug = re.sub(r"[^\w\s-]", "", heading).replace(" ", "-")
        count = counts[slug]
        counts[slug] += 1
        result.add(f"{slug}-{count}" if count else slug)
    return result


def check_markdown() -> dict[Path, str]:
    paths = sorted(ROOT.glob("*.md")) + sorted((ROOT / "docs").rglob("*.md"))
    documents = {path: path.read_text(encoding="utf-8") for path in paths}
    for path, text in documents.items():
        relative = path.relative_to(ROOT).as_posix()
        if sum(line.startswith("```") for line in text.splitlines()) % 2:
            raise SpecError(f"Unbalanced fenced blocks: {relative}")
        if re.search(
            r"(?<![\w./:])/workspace/|sandbox:|oai-library://|library_file_id", text
        ):
            raise SpecError(f"Private workspace reference: {relative}")
        for match in LINK.finditer(text):
            raw = match.group(1)
            target = urlsplit(raw.split(' "', maxsplit=1)[0])
            if target.scheme or target.netloc:
                continue
            resolved = (
                (path.parent / unquote(target.path)).resolve() if target.path else path
            )
            if not resolved.is_relative_to(ROOT) or not resolved.exists():
                raise SpecError(f"Broken local link in {relative}: {raw}")
            if target.fragment and resolved.suffix == ".md":
                content = documents.get(resolved, resolved.read_text(encoding="utf-8"))
                if unquote(target.fragment) not in headings(content):
                    raise SpecError(f"Broken heading link in {relative}: {raw}")
    return documents


def inventory(
    documents: dict[Path, str],
) -> tuple[dict[str, Requirement], dict[str, AcceptanceCase]]:
    requirements: dict[str, Requirement] = {}
    cases: dict[str, AcceptanceCase] = {}
    for stem, prefix in PREFIXES.items():
        path = ROOT / "docs" / "spec" / f"{stem}.md"
        if path not in documents:
            raise SpecError(f"Missing normative document: {stem}")
        source = path.relative_to(ROOT).as_posix()
        text = documents[path]
        defined = DEFINITION.findall(text)
        if not defined:
            raise SpecError(f"No requirements defined: {source}")
        for identifier in defined:
            if not identifier.startswith(f"{prefix}-") or identifier in requirements:
                raise SpecError(f"Duplicate or wrong-prefix requirement: {identifier}")
            requirements[identifier] = Requirement(identifier, source)
        for line in text.splitlines():
            if not line.startswith("|"):
                continue
            cells = [cell.strip() for cell in re.split(r"(?<!\\)\|", line.strip("|"))]
            identifier = cells[0].strip("`* ")
            if not CASE.fullmatch(identifier):
                continue
            if (
                len(cells) != 4
                or identifier in cases
                or not identifier.startswith(prefix)
            ):
                raise SpecError(f"Invalid or duplicate acceptance row: {identifier}")
            references = tuple(dict.fromkeys(REQUIREMENT.findall(cells[1])))
            if not references or not cells[2] or not cells[3]:
                raise SpecError(f"Incomplete acceptance case: {identifier}")
            cases[identifier] = AcceptanceCase(
                identifier, source, references, cells[2], cells[3]
            )
    covered: set[str] = set()
    for case in cases.values():
        for identifier in case.requirements:
            if identifier not in requirements:
                raise SpecError(
                    f"Undefined requirement in {case.identifier}: {identifier}"
                )
            covered.add(identifier)
    missing = sorted(requirements.keys() - covered)
    if missing:
        raise SpecError(f"Requirements without acceptance cases: {', '.join(missing)}")
    for path, text in documents.items():
        for identifier in REQUIREMENT.findall(text):
            if identifier not in requirements:
                raise SpecError(f"Undefined reference in {path.name}: {identifier}")
    return requirements, cases


def register_document(
    requirements: dict[str, Requirement], cases: dict[str, AcceptanceCase]
) -> dict[str, Json]:
    entries: list[Json] = []
    case_entries: list[Json] = []
    for identifier, requirement in sorted(requirements.items()):
        links: list[Json] = [
            case.identifier
            for case in sorted(cases.values(), key=lambda item: item.identifier)
            if identifier in case.requirements
        ]
        entries.append(
            {
                "id": identifier,
                "source": requirement.source,
                "acceptance_cases": links,
                "runtime_status": "not-run",
            }
        )
    for identifier, case in sorted(cases.items()):
        case_entries.append(
            {
                "id": identifier,
                "source": case.source,
                "scenario": case.scenario,
                "expected_result": case.expected_result,
                "runtime_status": "not-run",
            }
        )
    return {
        "schema_version": "1",
        "description": (
            "Generated from explicit normative acceptance tables. No runtime evidence."
        ),
        "requirements": entries,
        "cases": case_entries,
    }


def check_fixtures(requirements: dict[str, Requirement]) -> tuple[int, int]:
    schema = object_value(read_json(ROOT / "spec" / "command.schema.json"), "schema")
    Draft202012Validator.check_schema(schema)
    validator = cast(
        StructuralValidator,
        Draft202012Validator(schema, format_checker=FormatChecker()),
    )
    manifest = object_value(
        read_json(ROOT / "spec" / "fixtures" / "cases.json"), "fixtures"
    )
    cases = array_value(manifest.get("cases"), "fixtures.cases")
    seen: set[str] = set()
    domain_counterexamples = 0
    for item in cases:
        case = object_value(item, "fixture")
        identifier = text_value(case.get("id"), "fixture.id")
        if identifier in seen:
            raise SpecError(f"Duplicate fixture: {identifier}")
        seen.add(identifier)
        for value in array_value(case.get("requirements"), "fixture.requirements"):
            reference = text_value(value, "fixture requirement")
            if reference not in requirements:
                raise SpecError(f"Undefined fixture requirement: {reference}")
        expected = text_value(case.get("expected_schema"), "expected_schema")
        if expected not in {"valid", "invalid"}:
            raise SpecError(f"Invalid expected_schema in {identifier}")
        command = object_value(case.get("command"), "fixture.command")
        errors = list(validator.iter_errors(command))
        if bool(errors) != (expected == "invalid"):
            details = "; ".join(error.message for error in errors)
            raise SpecError(f"Schema expectation failed for {identifier}: {details}")
        keyword = case.get("expected_keyword")
        if keyword is not None and keyword not in {error.validator for error in errors}:
            raise SpecError(f"Wrong failure category for {identifier}: {keyword}")
        expected_domain = text_value(case.get("expected_domain"), "expected_domain")
        if expected_domain not in {"not-evaluated", "reject"}:
            raise SpecError(f"Invalid domain expectation in {identifier}")
        if expected_domain == "reject":
            if expected != "valid":
                raise SpecError(
                    f"Domain counterexample must pass structure: {identifier}"
                )
            domain_counterexamples += 1
    if not cases:
        raise SpecError("No structural fixtures")
    return len(cases), domain_counterexamples


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--write-register", action="store_true")
    arguments = parser.parse_args()
    documents = check_markdown()
    requirements, cases = inventory(documents)
    expected = register_document(requirements, cases)
    register_path = ROOT / "spec" / "requirements.json"
    if arguments.write_register:
        register_path.write_text(
            json.dumps(expected, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
        )
    elif read_json(register_path) != expected:
        raise SpecError("Requirement register differs; review and regenerate it")
    fixture_count, domain_count = check_fixtures(requirements)
    try:
        ci_job_count, ci_pin_count = check_ci_workflows(ROOT)
    except WorkflowContractError as exc:
        raise SpecError(str(exc)) from exc
    print(
        f"PASS: {len(documents)} Markdown files, {len(requirements)} requirements, "
        f"{len(cases)} acceptance cases, {fixture_count} structural fixtures, "
        f"{ci_job_count} CI jobs ({ci_pin_count} SHA-pinned actions)."
    )
    print(
        f"NOT RUN: all runtime acceptance cases and {domain_count} "
        "declared domain counterexamples."
    )
    print("External URL availability and rendered accessibility were not checked.")


if __name__ == "__main__":
    main()
