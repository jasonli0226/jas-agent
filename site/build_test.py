#!/usr/bin/env python3
"""Tests for the jas-agent static site generator."""

from __future__ import annotations

import json
import pathlib
import tempfile
import unittest

import build


class MarkdownRenderingTest(unittest.TestCase):
    def test_github_slugify_matches_github_anchors(self) -> None:
        seen: dict[str, int] = {}
        self.assertEqual(
            build.github_slugify("10. Unattended runs with a shell sandbox (`--sandbox`)", seen),
            "10-unattended-runs-with-a-shell-sandbox---sandbox",
        )
        self.assertEqual(
            build.github_slugify("Event log & resume", seen),
            "event-log--resume",
        )
        self.assertEqual(build.github_slugify("Overview", seen), "overview")
        self.assertEqual(build.github_slugify("Overview", seen), "overview-1")

    def test_inline_escapes_angle_brackets_and_preserves_code(self) -> None:
        rendered = build.render_inline(
            "Set `JAS_<KEY>` or `<UserCacheDir>` with **bold `shell` text** and [Run (`jas run`)](manual.md#exit-codes).",
            "docs/use-cases.md",
            "/jas-agent",
            "https://github.com/jasonli0226/jas-agent",
            build.SOURCE_TO_SLUG,
        )
        self.assertIn("<code>JAS_&lt;KEY&gt;</code>", rendered)
        self.assertIn("<code>&lt;UserCacheDir&gt;</code>", rendered)
        self.assertIn("<strong>bold <code>shell</code> text</strong>", rendered)
        self.assertIn('<a href="/jas-agent/manual/#exit-codes">Run (<code>jas run</code>)</a>', rendered)

    def test_relative_links_rewrite_to_site_and_github(self) -> None:
        self.assertEqual(
            build.rewrite_href(
                "manual.md#exit-codes", "docs/use-cases.md", "/jas-agent", "https://github.com/o/r", build.SOURCE_TO_SLUG
            ),
            "/jas-agent/manual/#exit-codes",
        )
        self.assertEqual(
            build.rewrite_href(
                "../README.md", "docs/manual.md", "/jas-agent", "https://github.com/o/r", build.SOURCE_TO_SLUG
            ),
            "/jas-agent/",
        )
        self.assertEqual(
            build.rewrite_href(
                "design/2026-11-02-session-awareness.md",
                "docs/design.md",
                "/jas-agent",
                "https://github.com/o/r",
                build.SOURCE_TO_SLUG,
            ),
            "https://github.com/o/r/blob/main/docs/design/2026-11-02-session-awareness.md",
        )

    def test_table_and_fenced_code_render(self) -> None:
        md = (
            "## Demo\n\n"
            "| Flag | Meaning |\n"
            "| --- | --- |\n"
            "| `--json` | stream events |\n\n"
            "```sh\n"
            "jas run \"hello\"\n"
            "```\n"
        )
        html_out, toc = build.render_markdown(
            md, "docs/manual.md", "/jas-agent", "https://github.com/o/r", build.SOURCE_TO_SLUG
        )
        self.assertEqual(toc, [(2, "demo", "Demo")])
        self.assertIn("<table>", html_out)
        self.assertIn("<code>--json</code>", html_out)
        self.assertIn('class="language-sh"', html_out)


class FullSiteBuildTest(unittest.TestCase):
    def test_full_site_builds_with_seo_and_zero_broken_links(self) -> None:
        repo_root = pathlib.Path(__file__).resolve().parent.parent
        config = json.loads((repo_root / "site" / "config.json").read_text(encoding="utf-8"))
        config["google_site_verification"] = "test-token-123"

        with tempfile.TemporaryDirectory() as tmp:
            out_dir = pathlib.Path(tmp) / "_site"
            urls = build.build_site(repo_root, out_dir, config)
            self.assertEqual(len(urls), 1 + len(build.DOC_PAGES))

            errors = build.check_site(out_dir, "/jas-agent")
            self.assertEqual(errors, [], f"broken links or anchors found: {errors}")

            index_html = (out_dir / "index.html").read_text(encoding="utf-8")
            self.assertIn("<title>jas-agent — Inline Go Coding Agent &amp; CI Harness</title>", index_html)
            self.assertIn('<link rel="canonical" href="https://jasonli0226.github.io/jas-agent/">', index_html)
            self.assertIn('<meta name="google-site-verification" content="test-token-123">', index_html)
            self.assertIn('"@type": "SoftwareApplication"', index_html)
            self.assertIn("og:image", index_html)

            sitemap = (out_dir / "sitemap.xml").read_text(encoding="utf-8")
            self.assertIn("https://jasonli0226.github.io/jas-agent/manual/", sitemap)
            robots = (out_dir / "robots.txt").read_text(encoding="utf-8")
            self.assertIn("Sitemap: https://jasonli0226.github.io/jas-agent/sitemap.xml", robots)

    def test_check_site_reports_missing_video_and_poster(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            out_dir = pathlib.Path(tmp)
            (out_dir / "index.html").write_text(
                '<video src="/jas-agent/assets/a.mp4" poster="/jas-agent/assets/a.png"></video>',
                encoding="utf-8",
            )
            errors = build.check_site(out_dir, "/jas-agent")
            self.assertIn("index.html: broken asset /jas-agent/assets/a.mp4", errors)
            self.assertIn("index.html: broken asset /jas-agent/assets/a.png", errors)


if __name__ == "__main__":
    unittest.main()
