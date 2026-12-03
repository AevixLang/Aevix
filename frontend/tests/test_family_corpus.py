"""Run the reference answers for the checked-in profile tasks."""

import json
from pathlib import Path

import pytest

from test_family_cli import family_cli, invoke


CORPUS = (
    Path(__file__).resolve().parents[2] / "tools" / "examples" / "family" / "corpus"
)


@pytest.mark.parametrize(
    ("name", "expected"),
    [
        ("generate", ["42", "true"]),
        ("edit", ["37", "false"]),
        ("repair-answer", ["42", "true"]),
    ],
)
def test_corpus_profile_runs(family_cli, name, expected):
    result = invoke(family_cli, profile=CORPUS / f"{name}.call")
    assert result.returncode == 0, result.stderr
    assert result.stdout.splitlines()[-2:] == expected


def test_corpus_bad_profile_identifies_the_field_to_repair(family_cli):
    result = invoke(
        family_cli,
        profile=CORPUS / "repair-input.call",
        options=("-diagnostics=json",),
    )
    assert result.returncode != 0
    assert result.stdout == ""
    diagnostic = json.loads(result.stderr)
    assert diagnostic["code"] == "E_TYPE"
    assert diagnostic["pointer"] == "#/arguments/0/accepted"
