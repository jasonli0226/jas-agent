#!/usr/bin/env python3
"""Zero-dependency static site generator for the jas-agent GitHub Pages site.

Reads canonical Markdown documentation from the repository (docs/*.md and
CHANGELOG.md), renders an SEO-optimized landing page and documentation pages,
and validates all internal links and heading anchors.
"""

from __future__ import annotations

import argparse
import datetime
import html
import json
import os
import pathlib
import shutil
import sys
import urllib.parse
from dataclasses import dataclass
from html.parser import HTMLParser
from typing import Iterable

from mdrender import github_slugify, render_inline, render_markdown, rewrite_href


@dataclass(frozen=True)
class DocPage:
    slug: str
    title: str
    nav_label: str
    description: str
    source: str


DOC_PAGES: tuple[DocPage, ...] = (
    DocPage(
        slug="manual",
        title="Manual — jas-agent",
        nav_label="Manual",
        description=(
            "Complete jas-agent (jas) CLI reference: commands, flags, inline chat "
            "keybindings, settings, approval ladder, OS sandbox, exit codes, and events."
        ),
        source="docs/manual.md",
    ),
    DocPage(
        slug="providers",
        title="Providers — jas-agent",
        nav_label="Providers",
        description=(
            "LLM provider setup recipes for jas-agent: OpenRouter, Ollama, vLLM, "
            "LM Studio, llama.cpp, OpenAI, DeepSeek, Groq, Foundry, and Anthropic."
        ),
        source="docs/providers.md",
    ),
    DocPage(
        slug="use-cases",
        title="Use Cases & Recipes — jas-agent",
        nav_label="Use Cases",
        description=(
            "Practical jas-agent workflows for inline pair programming, GitHub Actions "
            "CI audits, Docker sandboxing, scenarios, profiles, and agent delegation."
        ),
        source="docs/use-cases.md",
    ),
    DocPage(
        slug="event-log",
        title="Event Log Contract — jas-agent",
        nav_label="Event Log",
        description=(
            "Versioned v1 JSONL event log specification powering jas-agent events.jsonl, "
            "jas run --json streaming, crash-safe resume, and jas receipt verification."
        ),
        source="docs/event-log.md",
    ),
    DocPage(
        slug="design",
        title="Design Overview — jas-agent",
        nav_label="Design",
        description=(
            "Architecture of jas-agent: six core Go interfaces, cache-friendly prompt "
            "assembly, context elision, safety guardrails, and design trade-offs."
        ),
        source="docs/design.md",
    ),
    DocPage(
        slug="changelog",
        title="Changelog — jas-agent",
        nav_label="Changelog",
        description=(
            "Release history and changelog for jas-agent, the single-binary inline Go "
            "coding agent and scriptable CI harness."
        ),
        source="CHANGELOG.md",
    ),
)

SOURCE_TO_SLUG = {page.source: page.slug for page in DOC_PAGES}

LANDING_TITLE = "jas-agent — Inline Go Coding Agent & CI Harness"
LANDING_DESCRIPTION = (
    "jas-agent (jas) is a single-binary coding agent in Go: inline terminal chat for "
    "pair programming and scriptable jas run for CI, scripts, and agent delegation, "
    "with verifiable JSONL receipts."
)


def _base_path_from_url(base_url: str) -> str:
    parsed = urllib.parse.urlparse(base_url.rstrip("/"))
    return parsed.path.rstrip("/")


def _render_header(base_path: str, repo_url: str, active_slug: str) -> str:
    nav_html = "".join(
        f'<a href="{base_path}/{p.slug}/"'
        + (' class="active"' if p.slug == active_slug else "")
        + f">{html.escape(p.nav_label)}</a>"
        for p in DOC_PAGES
    )
    return (
        '<header class="site-header">'
        '<div class="header-inner">'
        f'<a class="brand" href="{base_path}/">'
        f'<img src="{base_path}/assets/favicon.svg" alt="" width="24" height="24">'
        '<span>jas-agent</span><span class="brand-badge">jas</span></a>'
        f'<nav class="top-nav" aria-label="Primary">{nav_html}</nav>'
        '<div class="header-actions">'
        f'<a class="icon-btn" href="{repo_url}">GitHub</a>'
        '<button class="icon-btn" id="theme-toggle" type="button" aria-label="Toggle color theme">Dark</button>'
        "</div>"
        "</div>"
        "</header>"
    )


def _render_footer(base_path: str, repo_url: str, pkg_url: str) -> str:
    return (
        '<footer class="site-footer">'
        '<div class="footer-inner">'
        f'<span><a href="{repo_url}">jas-agent</a> — Single-binary coding agent in Go (MIT License)</span>'
        '<div class="footer-links">'
        f'<a href="{base_path}/manual/">Manual</a>'
        f'<a href="{base_path}/use-cases/">Use Cases</a>'
        f'<a href="{pkg_url}">pkg.go.dev</a>'
        f'<a href="{repo_url}/releases">Releases</a>'
        f'<a href="{repo_url}">GitHub</a>'
        "</div>"
        "</div>"
        "</footer>"
    )


def _render_shell(
    *,
    title: str,
    description: str,
    canonical_url: str,
    base_url: str,
    base_path: str,
    repo_url: str,
    pkg_url: str,
    active_slug: str,
    body_html: str,
    google_verification: str = "",
    json_ld: dict | None = None,
) -> str:
    og_image = f"{base_url.rstrip('/')}/assets/og-image.png"
    verif_tag = (
        f'\n  <meta name="google-site-verification" content="{html.escape(google_verification, quote=True)}">'
        if google_verification
        else ""
    )
    ld_tag = (
        f'\n  <script type="application/ld+json">{json.dumps(json_ld, ensure_ascii=False)}</script>'
        if json_ld
        else ""
    )
    return (
        "<!doctype html>\n"
        '<html lang="en">\n'
        "<head>\n"
        '  <meta charset="utf-8">\n'
        '  <meta name="viewport" content="width=device-width, initial-scale=1">\n'
        f"  <title>{html.escape(title)}</title>\n"
        f'  <meta name="description" content="{html.escape(description, quote=True)}">\n'
        f'  <link rel="canonical" href="{html.escape(canonical_url, quote=True)}">\n'
        f'  <link rel="icon" type="image/svg+xml" href="{base_path}/assets/favicon.svg">\n'
        '  <meta property="og:type" content="website">\n'
        '  <meta property="og:site_name" content="jas-agent">\n'
        f'  <meta property="og:title" content="{html.escape(title, quote=True)}">\n'
        f'  <meta property="og:description" content="{html.escape(description, quote=True)}">\n'
        f'  <meta property="og:url" content="{html.escape(canonical_url, quote=True)}">\n'
        f'  <meta property="og:image" content="{html.escape(og_image, quote=True)}">\n'
        '  <meta property="og:image:width" content="1280">\n'
        '  <meta property="og:image:height" content="640">\n'
        '  <meta name="twitter:card" content="summary_large_image">\n'
        f'  <meta name="twitter:title" content="{html.escape(title, quote=True)}">\n'
        f'  <meta name="twitter:description" content="{html.escape(description, quote=True)}">\n'
        f'  <meta name="twitter:image" content="{html.escape(og_image, quote=True)}">{verif_tag}{ld_tag}\n'
        f'  <link rel="stylesheet" href="{base_path}/assets/style.css">\n'
        "</head>\n"
        "<body>\n"
        f"{_render_header(base_path, repo_url, active_slug)}\n"
        f"{body_html}\n"
        f"{_render_footer(base_path, repo_url, pkg_url)}\n"
        f'<script src="{base_path}/assets/app.js" defer></script>\n'
        "</body>\n"
        "</html>\n"
    )


def _render_doc_body(
    page: DocPage,
    content_html: str,
    toc: list[tuple[int, str, str]],
    base_path: str,
    repo_url: str,
) -> str:
    docs_nav = "".join(
        f'<li><a href="{base_path}/{p.slug}/"'
        + (' class="active"' if p.slug == page.slug else "")
        + f">{html.escape(p.nav_label)}</a></li>"
        for p in DOC_PAGES
    )
    toc_items = "".join(
        f'<li class="toc-h{level}"><a href="#{slug}">{html.escape(label)}</a></li>'
        for level, slug, label in toc
    )
    toc_section = (
        '<div class="sidebar-section"><p class="sidebar-title">On this page</p>'
        f'<ul class="toc-list">{toc_items}</ul></div>'
        if toc_items
        else ""
    )
    source_url = f"{repo_url}/blob/main/{page.source}"
    return (
        '<div class="docs-layout">'
        '<button class="icon-btn mobile-toc-toggle" id="mobile-toc-toggle" type="button" aria-expanded="false">'
        "Navigation &amp; Contents</button>"
        '<aside class="docs-sidebar" id="docs-sidebar" aria-label="Documentation navigation">'
        '<div class="sidebar-section"><p class="sidebar-title">Documentation</p>'
        f'<ul class="sidebar-nav">{docs_nav}</ul></div>'
        f"{toc_section}"
        "</aside>"
        '<main class="prose">'
        f"{content_html}"
        '<div class="doc-footer">'
        f'<span>Source: <a href="{source_url}">{html.escape(page.source)}</a></span>'
        f'<a href="{base_path}/">← Back to jas-agent home</a>'
        "</div>"
        "</main>"
        "</div>"
    )


def build_site(repo_root: pathlib.Path, out_dir: pathlib.Path, config: dict) -> list[str]:
    """Generate the complete static site into out_dir and return built URLs."""
    base_url = config["base_url"].rstrip("/")
    base_path = _base_path_from_url(base_url)
    repo_url = config["repo_url"].rstrip("/")
    pkg_url = config.get("pkg_url", "https://pkg.go.dev/github.com/jasonli0226/jas-agent")
    google_verification = os.environ.get(
        "GOOGLE_SITE_VERIFICATION", config.get("google_site_verification", "")
    ).strip()

    if out_dir.exists():
        shutil.rmtree(out_dir)
    assets_dir = out_dir / "assets"
    assets_dir.mkdir(parents=True)

    site_dir = repo_root / "site"
    for asset_src in (
        site_dir / "style.css",
        site_dir / "app.js",
        repo_root / "docs" / "assets" / "architecture-light.svg",
        repo_root / "docs" / "assets" / "architecture-dark.svg",
    ):
        shutil.copy2(asset_src, assets_dir / asset_src.name)

    static_dir = site_dir / "static"
    if static_dir.exists():
        for item in static_dir.iterdir():
            if item.is_file():
                shutil.copy2(item, assets_dir / item.name)

    landing_body = (
        (site_dir / "landing.html")
        .read_text(encoding="utf-8")
        .replace("{{BASE_PATH}}", base_path)
        .replace("{{REPO_URL}}", repo_url)
    )
    software_ld = {
        "@context": "https://schema.org",
        "@type": "SoftwareApplication",
        "name": "jas-agent",
        "alternateName": "jas",
        "applicationCategory": "DeveloperApplication",
        "operatingSystem": "Linux, macOS, Windows",
        "programmingLanguage": "Go",
        "license": "https://opensource.org/licenses/MIT",
        "url": f"{base_url}/",
        "codeRepository": repo_url,
        "description": LANDING_DESCRIPTION,
        "author": {
            "@type": "Person",
            "name": "Jason Li",
            "url": "https://github.com/jasonli0226",
        },
    }
    landing_html = _render_shell(
        title=LANDING_TITLE,
        description=LANDING_DESCRIPTION,
        canonical_url=f"{base_url}/",
        base_url=base_url,
        base_path=base_path,
        repo_url=repo_url,
        pkg_url=pkg_url,
        active_slug="",
        body_html=landing_body,
        google_verification=google_verification,
        json_ld=software_ld,
    )
    (out_dir / "index.html").write_text(landing_html, encoding="utf-8")

    sitemap_urls = [f"{base_url}/"]
    for page in DOC_PAGES:
        md_text = (repo_root / page.source).read_text(encoding="utf-8")
        content_html, toc = render_markdown(md_text, page.source, base_path, repo_url, SOURCE_TO_SLUG)
        body_html = _render_doc_body(page, content_html, toc, base_path, repo_url)
        canonical = f"{base_url}/{page.slug}/"
        full_html = _render_shell(
            title=page.title,
            description=page.description,
            canonical_url=canonical,
            base_url=base_url,
            base_path=base_path,
            repo_url=repo_url,
            pkg_url=pkg_url,
            active_slug=page.slug,
            body_html=body_html,
        )
        page_dir = out_dir / page.slug
        page_dir.mkdir(parents=True, exist_ok=True)
        (page_dir / "index.html").write_text(full_html, encoding="utf-8")
        sitemap_urls.append(canonical)

    not_found_body = (
        '<main class="container" style="padding: 80px 24px;">'
        "<h1>Page not found</h1>"
        "<p>The page you requested does not exist on the jas-agent docs site.</p>"
        f'<p><a class="btn btn-primary" href="{base_path}/">Go to jas-agent home</a></p>'
        "</main>"
    )
    (out_dir / "404.html").write_text(
        _render_shell(
            title="Page Not Found — jas-agent",
            description="Page not found on jas-agent documentation.",
            canonical_url=f"{base_url}/404.html",
            base_url=base_url,
            base_path=base_path,
            repo_url=repo_url,
            pkg_url=pkg_url,
            active_slug="",
            body_html=not_found_body,
        ),
        encoding="utf-8",
    )

    today = datetime.date.today().isoformat()
    url_entries = "\n".join(
        f"  <url>\n    <loc>{html.escape(u)}</loc>\n    <lastmod>{today}</lastmod>\n  </url>"
        for u in sitemap_urls
    )
    sitemap_xml = (
        '<?xml version="1.0" encoding="UTF-8"?>\n'
        '<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">\n'
        f"{url_entries}\n"
        "</urlset>\n"
    )
    (out_dir / "sitemap.xml").write_text(sitemap_xml, encoding="utf-8")
    (out_dir / "robots.txt").write_text(
        f"User-agent: *\nAllow: /\n\nSitemap: {base_url}/sitemap.xml\n",
        encoding="utf-8",
    )
    (out_dir / ".nojekyll").write_text("", encoding="utf-8")
    return sitemap_urls


class _PageInspector(HTMLParser):
    def __init__(self) -> None:
        super().__init__()
        self.ids: set[str] = set()
        self.links: list[str] = []
        self.srcs: list[str] = []

    def handle_starttag(self, tag: str, attrs: list[tuple[str, str | None]]) -> None:
        attr_map = dict(attrs)
        if attr_map.get("id"):
            self.ids.add(attr_map["id"])
        if tag == "a" and attr_map.get("href"):
            self.links.append(attr_map["href"])
        if tag in ("img", "script", "video") and attr_map.get("src"):
            self.srcs.append(attr_map["src"])
        if tag == "video" and attr_map.get("poster"):
            self.srcs.append(attr_map["poster"])
        if tag == "link" and attr_map.get("rel") == "stylesheet" and attr_map.get("href"):
            self.srcs.append(attr_map["href"])


def check_site(out_dir: pathlib.Path, base_path: str) -> list[str]:
    """Validate internal links, fragment anchors, and assets across built HTML."""
    errors: list[str] = []
    for required in ("index.html", "404.html", "sitemap.xml", "robots.txt", ".nojekyll"):
        if not (out_dir / required).is_file():
            errors.append(f"missing required output file: {required}")

    inspectors: dict[pathlib.Path, _PageInspector] = {}
    for html_file in sorted(out_dir.rglob("*.html")):
        parser = _PageInspector()
        parser.feed(html_file.read_text(encoding="utf-8"))
        inspectors[html_file] = parser

    def resolve_local(path_str: str) -> pathlib.Path | None:
        if base_path and path_str.startswith(base_path + "/"):
            rel = path_str[len(base_path) + 1 :]
        elif not base_path and path_str.startswith("/"):
            rel = path_str[1:]
        elif path_str == base_path:
            rel = ""
        else:
            return None
        candidate = out_dir / rel
        return candidate / "index.html" if candidate.is_dir() else candidate

    for html_file, inspector in inspectors.items():
        rel_src = html_file.relative_to(out_dir)
        for src in inspector.srcs:
            target = resolve_local(src)
            if target is not None and not target.is_file():
                errors.append(f"{rel_src}: broken asset {src}")
        for href in inspector.links:
            if href.startswith(("http://", "https://", "mailto:")):
                continue
            path_part, sep, frag = href.partition("#")
            if not path_part:
                if frag and frag not in inspector.ids:
                    errors.append(f"{rel_src}: missing local anchor #{frag}")
                continue
            target = resolve_local(path_part)
            if target is None:
                errors.append(f"{rel_src}: unexpected relative link {href}")
                continue
            if not target.is_file():
                errors.append(f"{rel_src}: broken link {href}")
                continue
            if sep and frag and target in inspectors and frag not in inspectors[target].ids:
                errors.append(f"{rel_src}: missing anchor #{frag} in {target.relative_to(out_dir)}")
    return errors


def main(argv: Iterable[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Build the jas-agent GitHub Pages site.")
    parser.add_argument("--out", default="_site", help="Output directory (default: _site)")
    parser.add_argument("--config", default="site/config.json", help="Config JSON path")
    parser.add_argument("--base-url", default="", help="Override base_url from config")
    parser.add_argument("--check", action="store_true", help="Verify all internal links and anchors")
    args = parser.parse_args(list(argv) if argv is not None else None)

    repo_root = pathlib.Path(__file__).resolve().parent.parent
    config = json.loads((repo_root / args.config).read_text(encoding="utf-8"))
    if args.base_url:
        config["base_url"] = args.base_url

    out_dir = pathlib.Path(args.out)
    if not out_dir.is_absolute():
        out_dir = repo_root / out_dir

    urls = build_site(repo_root, out_dir, config)
    print(f"Built {len(urls)} pages into {out_dir}")
    if args.check:
        errors = check_site(out_dir, _base_path_from_url(config["base_url"]))
        if errors:
            for err in errors:
                print(f"ERROR: {err}", file=sys.stderr)
            return 1
        print("Link and anchor check passed.")
    return 0


__all__ = [
    "DOC_PAGES",
    "SOURCE_TO_SLUG",
    "build_site",
    "check_site",
    "github_slugify",
    "render_inline",
    "render_markdown",
    "rewrite_href",
]


if __name__ == "__main__":
    raise SystemExit(main())
