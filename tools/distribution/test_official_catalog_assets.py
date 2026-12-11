"""Tests for preparing the first official qualified source package."""

from datetime import datetime, timedelta, timezone
from pathlib import Path
from tempfile import TemporaryDirectory
from unittest import TestCase

from pack_official_library import prepare_sources
from sign_official_catalog import merge_catalog


class OfficialCatalogAssets(TestCase):
    def test_only_the_codec_interface_is_public_in_the_prepared_source(self):
        with TemporaryDirectory() as work:
            folder = Path(work) / "source"
            prepare_sources(folder, "0.16.0")
            manifest = (folder / "aevix.toml").read_text()
            self.assertIn('name = "aevixlanguage"', manifest)
            self.assertIn('version = "0.16.0"', manifest)
            self.assertIn("Apache License", (folder / "LICENSE").read_text())
            source = (folder / "lib.aev").read_text()
            self.assertIn("pub func report_parse_row", source)
            self.assertIn("pub struct ReportRow", source)
            self.assertNotIn("pub func report_category_byte", source)

    def test_catalog_versions_never_replace_existing_archive_identity(self):
        now = datetime(2026, 12, 12, tzinfo=timezone.utc)
        example = {"name": "aevixlang/aevixlanguage", "version": "0.16.0", "archive_sha256": "a" * 64}
        another = dict(example, version="0.17.0")
        merged = merge_catalog([example], another, now, timedelta(days=30))
        self.assertEqual(merged["releases"], [example, another])
        self.assertEqual(merged["expires_at"], "2027-01-11T00:00:00Z")
        with self.assertRaisesRegex(ValueError, "already cataloged"):
            merge_catalog([example], dict(example, archive_sha256="b" * 64), now, timedelta(days=30))
