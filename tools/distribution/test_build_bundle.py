"""Regression tests for portable binary package assembly."""
from pathlib import Path
from unittest import TestCase
from unittest.mock import patch
from tempfile import TemporaryDirectory

from build_bundle import elf_dep, source_commit


class ElfDependencies(TestCase):
    def test_dependency_free_elf(self):
        with patch("build_bundle.output", side_effect=["statically linked", ""]):
            self.assertEqual(list(elf_dep(Path("/lib/libicudata.so"))), [])

    def test_still_rejects_unresolved_dependencies(self):
        with patch("build_bundle.output", return_value="libmissing.so => not found"):
            with self.assertRaisesRegex(RuntimeError, "cannot resolve libmissing"):
                list(elf_dep(Path("/lib/libloaded.so")))
        with patch("build_bundle.output", side_effect=["statically linked", "libmissing.so"]):
            with self.assertRaisesRegex(RuntimeError, "did not resolve"):
                list(elf_dep(Path("/lib/libloaded.so")))


class SourceCommit(TestCase):
    def test_export_requires_full_commit(self):
        with TemporaryDirectory() as tmp:
            root = Path(tmp)
            with self.assertRaisesRegex(ValueError, "verified Git source archive"):
                source_commit(root, None)
            with self.assertRaisesRegex(ValueError, "full lowercase"):
                source_commit(root, "bad123")
            self.assertEqual(source_commit(root, "e" * 40), "e" * 40)

    def test_checkout_rejects_conflicting_commit(self):
        with TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / ".git").touch()
            with patch("build_bundle.output", return_value="d" * 40):
                with self.assertRaisesRegex(ValueError, "does not match"):
                    source_commit(root, "e" * 40)
                self.assertEqual(source_commit(root, None), "d" * 40)
