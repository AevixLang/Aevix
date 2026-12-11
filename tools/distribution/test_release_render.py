"""Check the URLs of assets rendered after the public repository rename."""

import unittest
from render_release import formula, render_launcher


class ReleaseRenderTest(unittest.TestCase):
    def test_native_assets_use_the_canonical_repository(self):
        rows = {name: ("1" * 64, "2" * 64, "3" * 128)
                for name in ("darwin-arm64", "linux-amd64")}
        launcher = render_launcher("0.16.0", "4" * 64, rows)
        brew = formula("0.16.0", "5" * 64)
        canonical = "https://github.com/AevixLang/AevixLanguage/"
        self.assertIn(canonical + "releases/download/v0.16.0", launcher)
        self.assertIn(canonical + "releases/download/v0.16.0", brew)
        self.assertNotIn("https://github.com/AevixLang/Aevix/", launcher + brew)


if __name__ == "__main__":
    unittest.main()
