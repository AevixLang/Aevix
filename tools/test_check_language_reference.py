"""Regression cases for the versioned documentation checker."""

import importlib.util
import tempfile
import unittest
from contextlib import redirect_stdout
from io import StringIO
from pathlib import Path
from unittest.mock import patch

spec = importlib.util.spec_from_file_location(
    "check_language_reference", Path(__file__).with_name("check-language-reference.py")
)
checker = importlib.util.module_from_spec(spec)
spec.loader.exec_module(checker)


class ReferenceLinkTests(unittest.TestCase):
    def setUp(self):
        workspace = tempfile.TemporaryDirectory()
        self.addCleanup(workspace.cleanup)
        root = Path(workspace.name).resolve()
        self.reference = root / "docs" / "language"
        scope = patch.multiple(checker, ROOT=root, REFERENCE=self.reference)
        scope.start()
        self.addCleanup(scope.stop)
        for version in ("0.13.0", "0.14.0"):
            edition = self.reference / version
            edition.mkdir(parents=True)
            chapters = sorted(checker.CHAPTERS - {"README.md"})
            for name in chapters:
                (edition / name).write_text("# Chapter\n", encoding="utf-8")
            (edition / "README.md").write_text(
                "\n".join(f"[{name}]({name})" for name in chapters), encoding="utf-8"
            )

    def add_link(self, page, destination):
        with (self.reference / page).open("a", encoding="utf-8") as file:
            file.write(f"\n[example]({destination})\n")

    def test_self_contained_chapters_and_migration_navigation(self):
        (self.reference / "0.14.0" / "CHANGES.md").touch()
        self.add_link("0.13.0/types.md", "storage.md")
        self.add_link("0.13.0/README.md", "../0.14.0/CHANGES.md")
        self.add_link("0.14.0/CHANGES.md", "../0.13.0/README.md")
        with redirect_stdout(StringIO()):
            checker.check_editions()

    def test_existing_chapter_in_another_edition_is_rejected(self):
        self.add_link("0.13.0/types.md", "../%30.14.0/storage.md")
        with self.assertRaisesRegex(ValueError, "0.13.0/types.md:3: cross-edition link"):
            checker.check_editions()

    def test_missing_local_file_is_still_rejected(self):
        self.add_link("0.13.0/types.md", "missing.md")
        with self.assertRaisesRegex(ValueError, "0.13.0/types.md:3: invalid link"):
            checker.check_editions()


if __name__ == "__main__":
    unittest.main()
