"""Strict, zero-dependency YAML subset loader and emitter for booeluo configs.

Supported subset (fail-closed on tabs, anchors, merge keys, duplicate keys):
  - Mappings (block style) and empty flow `{}` / simple flow `{k: v, ...}`
  - Sequences (block `- item` style) and inline flow `[a, b, ...]`
  - Single-quoted and double-quoted strings, plain scalars
  - Booleans (`true`, `false`), null (`null`, `~`, empty), ints, floats
  - Full-line and inline `#` comments outside quotes
"""

from __future__ import annotations

import json
import re
from pathlib import Path
from typing import Any

INT_RE = re.compile(r"^[+-]?(?:0|[1-9][0-9]*)$")
FLOAT_RE = re.compile(r"^[+-]?(?:[0-9]+\.[0-9]+|[0-9]+e[+-]?[0-9]+)$", re.IGNORECASE)
SAFE_PLAIN_RE = re.compile(r"^[A-Za-z0-9_./:@+-][A-Za-z0-9_./:@+ -]*$")
YAML_RESERVED = {
    "true", "false", "null", "yes", "no", "on", "off", "y", "n", "~",
}


class YAMLError(ValueError):
    """Raised when YAML subset parsing fails."""


def _strip_comment(line: str, lineno: int) -> str:
    in_single = False
    in_double = False
    escaped = False
    for i, ch in enumerate(line):
        if escaped:
            escaped = False
            continue
        if in_double:
            if ch == "\\":
                escaped = True
            elif ch == '"':
                in_double = False
            continue
        if in_single:
            if ch == "'":
                in_single = False
            continue
        if ch == "\"":
            in_double = True
        elif ch == "'":
            in_single = True
        elif ch == "#" and (i == 0 or line[i - 1].isspace()):
            return line[:i].rstrip()
    if in_single or in_double:
        raise YAMLError(f"line {lineno}: unterminated quoted string")
    return line.rstrip()


def _split_top_level(text: str, sep: str, lineno: int) -> list[str]:
    parts: list[str] = []
    buf: list[str] = []
    depth = 0
    in_single = False
    in_double = False
    escaped = False
    for ch in text:
        if escaped:
            buf.append(ch)
            escaped = False
            continue
        if in_double:
            buf.append(ch)
            if ch == "\\":
                escaped = True
            elif ch == '"':
                in_double = False
            continue
        if in_single:
            buf.append(ch)
            if ch == "'":
                in_single = False
            continue
        if ch == '"':
            in_double = True
            buf.append(ch)
        elif ch == "'":
            in_single = True
            buf.append(ch)
        elif ch in "[{":
            depth += 1
            buf.append(ch)
        elif ch in "]}":
            depth -= 1
            if depth < 0:
                raise YAMLError(f"line {lineno}: unmatched closing bracket")
            buf.append(ch)
        elif ch == sep and depth == 0:
            parts.append("".join(buf).strip())
            buf = []
        else:
            buf.append(ch)
    if depth != 0 or in_single or in_double:
        raise YAMLError(f"line {lineno}: unclosed flow collection or quote")
    tail = "".join(buf).strip()
    if tail:
        parts.append(tail)
    return parts


def _find_mapping_colon(text: str, lineno: int) -> int:
    in_single = False
    in_double = False
    escaped = False
    for i, ch in enumerate(text):
        if escaped:
            escaped = False
            continue
        if in_double:
            if ch == "\\":
                escaped = True
            elif ch == '"':
                in_double = False
            continue
        if in_single:
            if ch == "'":
                in_single = False
            continue
        if ch == '"':
            in_double = True
        elif ch == "'":
            in_single = True
        elif ch == ":":
            if i + 1 == len(text) or text[i + 1].isspace():
                return i
    return -1


def _parse_double_quoted(raw: str, lineno: int) -> str:
    out: list[str] = []
    i = 1
    end = len(raw) - 1
    while i < end:
        ch = raw[i]
        if ch == "\\":
            i += 1
            if i >= end:
                raise YAMLError(f"line {lineno}: trailing backslash in string")
            esc = raw[i]
            mapping = {"n": "\n", "r": "\r", "t": "\t", "\\": "\\", '"': '"', "/": "/"}
            if esc not in mapping:
                raise YAMLError(f"line {lineno}: unsupported escape \\{esc}")
            out.append(mapping[esc])
        else:
            out.append(ch)
        i += 1
    return "".join(out)


def _parse_scalar(raw: str, lineno: int) -> Any:
    s = raw.strip()
    if s == "" or s in ("null", "Null", "NULL", "~"):
        return None
    if s in ("true", "True", "TRUE"):
        return True
    if s in ("false", "False", "FALSE"):
        return False
    if s.startswith("&") or s.startswith("*") or s.startswith("<<"):
        raise YAMLError(f"line {lineno}: YAML anchors/aliases/merge keys are not supported")
    if s.startswith("[") and s.endswith("]"):
        inner = s[1:-1].strip()
        if not inner:
            return []
        return [_parse_scalar(part, lineno) for part in _split_top_level(inner, ",", lineno)]
    if s.startswith("{") and s.endswith("}"):
        inner = s[1:-1].strip()
        if not inner:
            return {}
        result: dict[str, Any] = {}
        for part in _split_top_level(inner, ",", lineno):
            colon = _find_mapping_colon(part, lineno)
            if colon < 0:
                raise YAMLError(f"line {lineno}: expected key: value inside flow mapping")
            key = str(_parse_scalar(part[:colon], lineno))
            if key in result:
                raise YAMLError(f"line {lineno}: duplicate key {key!r}")
            result[key] = _parse_scalar(part[colon + 1 :], lineno)
        return result
    if s.startswith('"') and s.endswith('"') and len(s) >= 2:
        return _parse_double_quoted(s, lineno)
    if s.startswith("'") and s.endswith("'") and len(s) >= 2:
        return s[1:-1].replace("''", "'")
    if INT_RE.match(s):
        return int(s)
    if FLOAT_RE.match(s):
        return float(s)
    return s


def _tokenize(text: str) -> list[tuple[int, int, str]]:
    tokens: list[tuple[int, int, str]] = []
    for lineno, raw_line in enumerate(text.splitlines(), start=1):
        if raw_line.startswith("\t") or re.match(r"^ +\t", raw_line):
            raise YAMLError(f"line {lineno}: tabs are forbidden in YAML indentation")
        stripped = _strip_comment(raw_line, lineno)
        if not stripped.strip():
            continue
        indent = len(stripped) - len(stripped.lstrip(" "))
        content = stripped.lstrip(" ")
        if content in ("---", "..."):
            continue
        tokens.append((lineno, indent, content))
    return tokens


def _parse_block(tokens: list[tuple[int, int, str]], pos: int, indent: int) -> tuple[Any, int]:
    lineno, cur_indent, content = tokens[pos]
    if cur_indent != indent:
        raise YAMLError(f"line {lineno}: unexpected indentation (got {cur_indent}, expected {indent})")
    if content == "-" or content.startswith("- "):
        return _parse_sequence(tokens, pos, indent)
    return _parse_mapping(tokens, pos, indent)


def _parse_sequence(tokens: list[tuple[int, int, str]], pos: int, indent: int) -> tuple[list[Any], int]:
    items: list[Any] = []
    while pos < len(tokens):
        lineno, cur_indent, content = tokens[pos]
        if cur_indent < indent:
            break
        if cur_indent > indent:
            raise YAMLError(f"line {lineno}: unexpected indent in sequence")
        if not (content == "-" or content.startswith("- ")):
            break
        rest = "" if content == "-" else content[2:].strip()
        pos += 1
        if not rest:
            if pos < len(tokens) and tokens[pos][1] > indent:
                val, pos = _parse_block(tokens, pos, tokens[pos][1])
                items.append(val)
            else:
                items.append(None)
        else:
            colon = _find_mapping_colon(rest, lineno)
            if colon >= 0 and not rest.startswith(('"', "'", "{", "[")):
                # Inline dict starting a sequence item
                key = str(_parse_scalar(rest[:colon], lineno))
                vraw = rest[colon + 1 :].strip()
                item: dict[str, Any] = {}
                if vraw:
                    item[key] = _parse_scalar(vraw, lineno)
                elif pos < len(tokens) and tokens[pos][1] > indent + 2:
                    item[key], pos = _parse_block(tokens, pos, tokens[pos][1])
                else:
                    item[key] = None
                if pos < len(tokens) and tokens[pos][1] > indent:
                    sub_indent = tokens[pos][1]
                    extra, pos = _parse_mapping(tokens, pos, sub_indent)
                    for ek, ev in extra.items():
                        if ek in item:
                            raise YAMLError(f"line {lineno}: duplicate key {ek!r} in sequence mapping")
                        item[ek] = ev
                items.append(item)
            else:
                items.append(_parse_scalar(rest, lineno))
    return items, pos


def _parse_mapping(tokens: list[tuple[int, int, str]], pos: int, indent: int) -> tuple[dict[str, Any], int]:
    result: dict[str, Any] = {}
    while pos < len(tokens):
        lineno, cur_indent, content = tokens[pos]
        if cur_indent < indent:
            break
        if cur_indent > indent:
            raise YAMLError(f"line {lineno}: unexpected indent in mapping")
        if content == "-" or content.startswith("- "):
            raise YAMLError(f"line {lineno}: unexpected sequence item inside mapping")
        colon = _find_mapping_colon(content, lineno)
        if colon < 0:
            raise YAMLError(f"line {lineno}: expected `key: value` mapping entry")
        key_raw = content[:colon].strip()
        if key_raw == "":
            raise YAMLError(f"line {lineno}: empty mapping key")
        key = str(_parse_scalar(key_raw, lineno))
        if key in result:
            raise YAMLError(f"line {lineno}: duplicate mapping key {key!r}")
        vraw = content[colon + 1 :].strip()
        pos += 1
        if vraw:
            result[key] = _parse_scalar(vraw, lineno)
        elif pos < len(tokens) and tokens[pos][1] > indent:
            val, pos = _parse_block(tokens, pos, tokens[pos][1])
            result[key] = val
        elif pos < len(tokens) and tokens[pos][1] == indent and (
            tokens[pos][2] == "-" or tokens[pos][2].startswith("- ")
        ):
            val, pos = _parse_sequence(tokens, pos, indent)
            result[key] = val
        else:
            result[key] = None
    return result, pos


def load_yaml(text: str) -> Any:
    tokens = _tokenize(text)
    if not tokens:
        return {}
    if tokens[0][1] != 0:
        raise YAMLError(f"line {tokens[0][0]}: top-level document must start at column 0")
    data, pos = _parse_block(tokens, 0, 0)
    if pos != len(tokens):
        raise YAMLError(f"line {tokens[pos][0]}: trailing unexpected content")
    return data


def load_config_file(path: Path) -> dict[str, Any]:
    raw = path.read_text(encoding="utf-8")
    if path.suffix.lower() == ".json":
        data = json.loads(raw)
    else:
        data = load_yaml(raw)
    if not isinstance(data, dict):
        raise YAMLError(f"{path}: top-level config must be a mapping")
    return data


def _format_scalar(val: Any) -> str:
    if val is None:
        return "null"
    if isinstance(val, bool):
        return "true" if val else "false"
    if isinstance(val, (int, float)):
        return str(val)
    s = str(val)
    if s == "" or s.lower() in YAML_RESERVED or INT_RE.match(s) or FLOAT_RE.match(s):
        return json.dumps(s, ensure_ascii=False)
    if SAFE_PLAIN_RE.match(s) and s == s.strip() and " #" not in s and ": " not in s and not s.endswith(":"):
        return s
    return json.dumps(s, ensure_ascii=False)


def dump_yaml(data: Any, indent: int = 0) -> str:
    pad = " " * indent
    if isinstance(data, dict):
        if not data:
            return "{}"
        lines: list[str] = []
        for k, v in data.items():
            key = _format_scalar(str(k))
            if isinstance(v, dict):
                if not v:
                    lines.append(f"{pad}{key}: {{}}")
                else:
                    lines.append(f"{pad}{key}:")
                    lines.append(dump_yaml(v, indent + 2))
            elif isinstance(v, list):
                if not v:
                    lines.append(f"{pad}{key}: []")
                else:
                    lines.append(f"{pad}{key}:")
                    for item in v:
                        if isinstance(item, (dict, list)) and item:
                            rendered = dump_yaml(item, indent + 2).splitlines()
                            lines.append(f"{pad}  - {rendered[0].lstrip()}")
                            lines.extend(rendered[1:])
                        else:
                            lines.append(f"{pad}  - {_format_scalar(item)}")
            else:
                lines.append(f"{pad}{key}: {_format_scalar(v)}")
        return "\n".join(lines)
    if isinstance(data, list):
        if not data:
            return "[]"
        return "\n".join(f"{pad}- {_format_scalar(item)}" for item in data)
    return f"{pad}{_format_scalar(data)}"
