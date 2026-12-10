"""Cuts a message into requests, as examples/deviance/segment.py of
indecis does: lines, bullets, sentence ends, commas, and "et" before a
new request ("et donne-moi")."""
import re

SPLIT = re.compile(r"\n+|\s+[-•*]\s+|(?<=[.!?;:])\s+")
COMMA = re.compile(r",\s+|\s+et\s+(?=\w+\s+(?:moi|nous|-moi|-nous)\b)")


def segments(text, commas=True):
    parts = [p.strip(" -•*\t") for p in SPLIT.split(text)]
    if commas:
        parts = [q.strip() for p in parts for q in COMMA.split(p)]
    return [p for p in parts if len(p.split()) >= 2]
