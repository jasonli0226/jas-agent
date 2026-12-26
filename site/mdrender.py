"""Zero-dependency GitHub-flavored Markdown renderer for the jas-agent site."""

from __future__ import annotations

import html
import posixpath
import re
from typing import Mapping


def strip_markdown_inline(text: str) -> str:
    """Strip inline Markdown syntax to approximate GitHub heading plain text."""
    text = re.sub(r"`([^`]*)`", r"\1", text)
    text = re.sub(r"!\[([^\]]*)\]\([^)]+\)", r"\1", text)
    text = re.sub(r"\[([^\]]+)\]\([^)]+\)", r"\1", text)
    text = re.sub(r"\*\*([^*]+)\*\*", r"\1", text)
    text = re.sub(r"\*([^*]+)\*", r"\1", text)
    text = re.sub(r"~~([^~]+)~~", r"\1", text)
    return text.strip()


def github_slugify(heading_text: str, seen: dict[str, int]) -> str:
    """Match github-slugger anchor IDs so cross-document #fragments resolve."""
    plain = strip_markdown_inline(heading_text).lower()
    chars: list[str] = []
    for ch in plain:
        if ch == " ":
            chars.append("-")
        elif ch == "-" or ch == "_" or ch.isalnum():
            chars.append(ch)
    base = "".join(chars) or "section"
    count = seen.get(base, 0)
    seen[base] = count + 1
    return base if count == 0 else f"{base}-{count}"


def rewrite_href(
    href: str,
    source_doc: str,
    base_path: str,
    repo_url: str,
    source_to_slug: Mapping[str, str],
) -> str:
    """Rewrite relative repository links to site routes or GitHub blob URLs."""
    href = href.strip()
    if not href or href.startswith(("#", "http://", "https://", "mailto:")):
        return href

    path_part, sep, frag = href.partition("#")
    frag_suffix = f"#{frag}" if sep else ""
    if not path_part:
        return frag_suffix

    source_dir = posixpath.dirname(source_doc)
    resolved = posixpath.normpath(posixpath.join(source_dir, path_part))
    if resolved == "README.md":
        return f"{base_path}/{frag_suffix}"
    if resolved in source_to_slug:
        return f"{base_path}/{source_to_slug[resolved]}/{frag_suffix}"
    if resolved.startswith(".."):
        return href
    return f"{repo_url}/blob/main/{resolved}{frag_suffix}"


_INLINE_RE = re.compile(
    r"!\[([^\]]*)\]\(([^)\s]+)\)"
    r"|\[([^\]]+)\]\(([^)\s]+)\)"
    r"|\*\*(.+?)\*\*"
    r"|~~(.+?)~~"
    r"|(?<!\*)\*([^*\n]+?)\*(?!\*)"
)


def _format_plain_segment(
    text: str,
    source_doc: str,
    base_path: str,
    repo_url: str,
    source_to_slug: Mapping[str, str],
) -> str:
    out: list[str] = []
    pos = 0
    for match in _INLINE_RE.finditer(text):
        if match.start() > pos:
            out.append(html.escape(text[pos : match.start()]))
        if match.group(1) is not None:
            alt = html.escape(match.group(1))
            src = html.escape(
                rewrite_href(match.group(2), source_doc, base_path, repo_url, source_to_slug),
                quote=True,
            )
            out.append(f'<img src="{src}" alt="{alt}">')
        elif match.group(3) is not None:
            label = render_inline(match.group(3), source_doc, base_path, repo_url, source_to_slug)
            href = html.escape(
                rewrite_href(match.group(4), source_doc, base_path, repo_url, source_to_slug),
                quote=True,
            )
            out.append(f'<a href="{href}">{label}</a>')
        elif match.group(5) is not None:
            inner = render_inline(match.group(5), source_doc, base_path, repo_url, source_to_slug)
            out.append(f"<strong>{inner}</strong>")
        elif match.group(6) is not None:
            inner = render_inline(match.group(6), source_doc, base_path, repo_url, source_to_slug)
            out.append(f"<del>{inner}</del>")
        elif match.group(7) is not None:
            inner = render_inline(match.group(7), source_doc, base_path, repo_url, source_to_slug)
            out.append(f"<em>{inner}</em>")
        pos = match.end()
    if pos < len(text):
        out.append(html.escape(text[pos:]))
    return "".join(out)


def render_inline(
    text: str,
    source_doc: str,
    base_path: str,
    repo_url: str,
    source_to_slug: Mapping[str, str],
) -> str:
    """Render inline Markdown while keeping inline code spans verbatim."""
    code_tokens: list[str] = []
    parts: list[str] = []
    i = 0
    buf_start = 0
    n = len(text)
    while i < n:
        if text[i] == "`":
            tick_end = i
            while tick_end < n and text[tick_end] == "`":
                tick_end += 1
            ticks = text[i:tick_end]
            close = text.find(ticks, tick_end)
            if close != -1:
                if i > buf_start:
                    parts.append(text[buf_start:i])
                code_text = text[tick_end:close]
                if len(code_text) >= 2 and code_text.startswith(" ") and code_text.endswith(" ") and code_text.strip():
                    code_text = code_text[1:-1]
                code_tokens.append(f"<code>{html.escape(code_text)}</code>")
                parts.append(f"\x00CODE{len(code_tokens) - 1}\x00")
                i = close + len(ticks)
                buf_start = i
                continue
            i = tick_end
        else:
            i += 1
    if buf_start < n:
        parts.append(text[buf_start:])

    rendered = _format_plain_segment("".join(parts), source_doc, base_path, repo_url, source_to_slug)
    for idx, code_html in enumerate(code_tokens):
        rendered = rendered.replace(f"\x00CODE{idx}\x00", code_html)
    return rendered


def _split_table_row(line: str) -> list[str]:
    stripped = line.strip()
    if stripped.startswith("|"):
        stripped = stripped[1:]
    if stripped.endswith("|") and not stripped.endswith("\\|"):
        stripped = stripped[:-1]
    cells: list[str] = []
    cur: list[str] = []
    in_code = False
    i = 0
    while i < len(stripped):
        ch = stripped[i]
        if ch == "\\" and i + 1 < len(stripped) and stripped[i + 1] == "|":
            cur.append("|")
            i += 2
            continue
        if ch == "`":
            in_code = not in_code
            cur.append(ch)
        elif ch == "|" and not in_code:
            cells.append("".join(cur).strip())
            cur = []
        else:
            cur.append(ch)
        i += 1
    cells.append("".join(cur).strip())
    return cells


def _is_table_divider(line: str) -> bool:
    stripped = line.strip()
    if "|" not in stripped:
        return False
    cells = _split_table_row(stripped)
    return bool(cells) and all(re.fullmatch(r":?-{3,}:?", c.strip()) for c in cells)


def _is_list_item(line: str) -> tuple[str, int, str] | None:
    m = re.match(r"^(\s*)([-*+])(\s+)(.*)$", line)
    if m:
        return ("ul", len(m.group(1)), m.group(4))
    m = re.match(r"^(\s*)(\d+\.)(\s+)(.*)$", line)
    if m:
        return ("ol", len(m.group(1)), m.group(4))
    return None


def _render_code_block(code_lines: list[str], lang: str) -> str:
    code_text = "\n".join(code_lines)
    escaped_code = html.escape(code_text)
    copy_attr = html.escape(code_text, quote=True)
    lang_label = html.escape(lang) if lang else "text"
    lang_class = f' class="language-{html.escape(lang, quote=True)}"' if lang else ""
    return (
        '<div class="code-block">'
        f'<div class="code-block-bar"><span>{lang_label}</span>'
        f'<button class="copy-btn" type="button" data-copy="{copy_attr}">Copy</button></div>'
        f"<pre><code{lang_class}>{escaped_code}</code></pre>"
        "</div>"
    )


def _render_table(
    lines: list[str],
    start: int,
    source_doc: str,
    base_path: str,
    repo_url: str,
    source_to_slug: Mapping[str, str],
) -> tuple[str, int]:
    headers = _split_table_row(lines[start])
    i = start + 2
    rows: list[list[str]] = []
    while i < len(lines) and lines[i].strip() and "|" in lines[i]:
        rows.append(_split_table_row(lines[i]))
        i += 1
    th_cells = "".join(
        f"<th>{render_inline(cell, source_doc, base_path, repo_url, source_to_slug)}</th>"
        for cell in headers
    )
    body_rows: list[str] = []
    for row in rows:
        padded = row + [""] * max(0, len(headers) - len(row))
        tds = "".join(
            f"<td>{render_inline(cell, source_doc, base_path, repo_url, source_to_slug)}</td>"
            for cell in padded[: len(headers)]
        )
        body_rows.append(f"<tr>{tds}</tr>")
    table_html = (
        f'<div class="table-wrap"><table><thead><tr>{th_cells}</tr></thead>'
        f'<tbody>{"".join(body_rows)}</tbody></table></div>'
    )
    return table_html, i


def _render_list(
    lines: list[str],
    start: int,
    source_doc: str,
    base_path: str,
    repo_url: str,
    source_to_slug: Mapping[str, str],
    slug_counts: dict[str, int],
) -> tuple[str, list[tuple[int, str, str]], int]:
    first = _is_list_item(lines[start])
    assert first is not None
    list_tag, base_indent, _ = first
    items_html: list[str] = []
    toc: list[tuple[int, str, str]] = []
    i = start
    n = len(lines)
    while i < n:
        cur_item = _is_list_item(lines[i])
        if not cur_item or cur_item[0] != list_tag or cur_item[1] != base_indent:
            break
        item_lines = [cur_item[2]]
        i += 1
        while i < n:
            nxt = lines[i]
            if not nxt.strip():
                if i + 1 < n and (len(lines[i + 1]) - len(lines[i + 1].lstrip())) > base_indent:
                    item_lines.append("")
                    i += 1
                    continue
                break
            nxt_indent = len(nxt) - len(nxt.lstrip())
            nxt_item = _is_list_item(nxt)
            if nxt_item and nxt_item[1] <= base_indent:
                break
            if nxt_indent > base_indent:
                item_lines.append(nxt[min(nxt_indent, base_indent + 2) :])
                i += 1
            else:
                break
        has_blocks = any(
            not ln.strip() or _is_list_item(ln) or ln.strip().startswith(("```", "~~~", ">"))
            for ln in item_lines[1:]
        )
        if has_blocks:
            sub_html, sub_toc = render_markdown(
                "\n".join(item_lines), source_doc, base_path, repo_url, source_to_slug, slug_counts
            )
            toc.extend(sub_toc)
            items_html.append(f"<li>{sub_html}</li>")
        else:
            joined = " ".join(ln.strip() for ln in item_lines if ln.strip())
            items_html.append(
                f"<li>{render_inline(joined, source_doc, base_path, repo_url, source_to_slug)}</li>"
            )
    return f"<{list_tag}>{''.join(items_html)}</{list_tag}>", toc, i


def render_markdown(
    md_text: str,
    source_doc: str,
    base_path: str,
    repo_url: str,
    source_to_slug: Mapping[str, str],
    seen_slugs: dict[str, int] | None = None,
) -> tuple[str, list[tuple[int, str, str]]]:
    """Render GitHub-flavored Markdown into HTML and extract TOC entries."""
    lines = md_text.replace("\r\n", "\n").split("\n")
    slug_counts = seen_slugs if seen_slugs is not None else {}
    toc: list[tuple[int, str, str]] = []
    out: list[str] = []
    i = 0
    n = len(lines)

    while i < n:
        line = lines[i]
        stripped = line.strip()
        if not stripped:
            i += 1
            continue

        fence_match = re.match(r"^\s*(`{3,}|~{3,})\s*([^\s`]*)\s*$", line)
        if fence_match:
            fence_char = fence_match.group(1)[0]
            fence_len = len(fence_match.group(1))
            lang = fence_match.group(2)
            code_lines: list[str] = []
            i += 1
            close_re = re.compile(rf"^\s*{re.escape(fence_char)}{{{fence_len},}}\s*$")
            while i < n and not close_re.match(lines[i]):
                code_lines.append(lines[i])
                i += 1
            if i < n:
                i += 1
            out.append(_render_code_block(code_lines, lang))
            continue

        heading_match = re.match(r"^(#{1,6})\s+(.+?)\s*#*\s*$", line)
        if heading_match:
            level = len(heading_match.group(1))
            raw_title = heading_match.group(2)
            slug = github_slugify(raw_title, slug_counts)
            rendered = render_inline(raw_title, source_doc, base_path, repo_url, source_to_slug)
            if level in (2, 3):
                toc.append((level, slug, strip_markdown_inline(raw_title)))
            anchor = (
                f'<a class="heading-anchor" href="#{slug}" aria-label="Link to section">#</a>'
                if level >= 2
                else ""
            )
            out.append(f'<h{level} id="{slug}">{rendered}{anchor}</h{level}>')
            i += 1
            continue

        if re.fullmatch(r"([-*_])(\s*\1){2,}", stripped):
            out.append("<hr>")
            i += 1
            continue

        if stripped.startswith(">"):
            quote_lines: list[str] = []
            while i < n and lines[i].strip().startswith(">"):
                q = lines[i].lstrip()
                quote_lines.append(q[2:] if q.startswith("> ") else q[1:])
                i += 1
            inner_html, inner_toc = render_markdown(
                "\n".join(quote_lines), source_doc, base_path, repo_url, source_to_slug, slug_counts
            )
            toc.extend(inner_toc)
            out.append(f"<blockquote>{inner_html}</blockquote>")
            continue

        if "|" in line and i + 1 < n and _is_table_divider(lines[i + 1]):
            table_html, i = _render_table(lines, i, source_doc, base_path, repo_url, source_to_slug)
            out.append(table_html)
            continue

        if _is_list_item(line):
            list_html, list_toc, i = _render_list(
                lines, i, source_doc, base_path, repo_url, source_to_slug, slug_counts
            )
            toc.extend(list_toc)
            out.append(list_html)
            continue

        para_lines = [stripped]
        i += 1
        while i < n:
            nxt = lines[i]
            nxt_s = nxt.strip()
            if (
                not nxt_s
                or re.match(r"^(#{1,6})\s+", nxt)
                or re.match(r"^\s*(`{3,}|~{3,})", nxt)
                or nxt_s.startswith(">")
                or _is_list_item(nxt)
                or re.fullmatch(r"([-*_])(\s*\1){2,}", nxt_s)
                or ("|" in nxt and i + 1 < n and _is_table_divider(lines[i + 1]))
            ):
                break
            para_lines.append(nxt_s)
            i += 1
        out.append(
            f'<p>{render_inline(" ".join(para_lines), source_doc, base_path, repo_url, source_to_slug)}</p>'
        )

    return "\n".join(out), toc
