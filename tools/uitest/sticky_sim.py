#!/usr/bin/env python3

from __future__ import annotations

from dataclasses import dataclass, field
from typing import List, Optional


@dataclass
class Node:
    name: str
    is_folder: bool = False
    expanded: bool = False
    list_h: int = 24
    band_h: int = 24
    depth: int = 0
    parent: Optional["Node"] = None
    children: List["Node"] = field(default_factory=list)


def assign(root: Node, depth: int = 0, parent: Optional[Node] = None) -> None:
    root.depth = depth
    root.parent = parent
    for c in root.children:
        assign(c, depth + 1, root)


def flatten(root: Node) -> List[Node]:
    out: List[Node] = [root]
    if root.expanded:
        for c in root.children:
            out.extend(flatten(c))
    return out


@dataclass
class Position:
    first: int = 0
    offset: int = 0


def list_advance(pos: Position, heights: List[int], delta: int) -> None:
    n = len(heights)
    pos.offset += delta
    while pos.first < n - 1 and pos.offset >= heights[pos.first]:
        pos.offset -= heights[pos.first]
        pos.first += 1
    while pos.first > 0 and pos.offset < 0:
        pos.first -= 1
        pos.offset += heights[pos.first]
    if pos.first == 0 and pos.offset < 0:
        pos.offset = 0


BORDER = 1


@dataclass
class Band:
    names: List[str]
    band_h: int
    reserve: int
    entering: bool
    mode: str = "none"
    leaving: Optional[str] = None
    entering_name: Optional[str] = None


def _ancestors(top: Node) -> List[Node]:
    anc: List[Node] = []
    p = top.parent
    while p is not None:
        anc.append(p)
        p = p.parent
    anc.reverse()
    return anc


def sticky_headers(snap: List[Node], pos: Position, viewport_h: int,
                   max_rows_enabled: bool = True, fixed: bool = False) -> Band:
    first = pos.first
    if first < 0 or first >= len(snap):
        return Band([], 0, 0, False)
    top = snap[first]

    anc = _ancestors(top)

    entering = ((top.is_folder or top.depth == 0) and top.expanded and
                first + 1 < len(snap) and snap[first + 1].parent is top)

    mode = "none"
    leaving = None
    if entering:
        if not fixed:
            mode = "descent"
        else:
            descent = first == 0 or snap[first - 1] is top.parent
            if descent:
                mode = "descent"
            else:
                o = snap[first - 1]
                while o is not None and o.parent is not top.parent:
                    o = o.parent
                if o is not None and o is not top and o.parent is top.parent:
                    mode = "swap"
                    leaving = o
                else:
                    mode = "descent"

    if mode == "descent":
        anc = anc + [top]
    if not anc and mode != "swap":
        return Band([], 0, 0, False)

    if max_rows_enabled:
        approx_h = 24
        max_rows = viewport_h // approx_h - 2
        if max_rows >= 1 and len(anc) > max_rows:
            anc = anc[len(anc) - max_rows:]

    band_rows = len(anc) + (1 if mode == "swap" else 0)
    band_h = sum(a.band_h for a in anc) + (top.band_h if mode == "swap" else 0) + BORDER

    reserve = band_h
    if mode == "descent":
        band_row_h = (band_h - BORDER) // len(anc)
        off = pos.offset
        if off > band_row_h:
            off = band_row_h
        if off < 0:
            off = 0
        reserve = band_h - band_row_h + off
    if reserve < 0:
        reserve = 0

    return Band(
        names=[a.name for a in anc],
        band_h=band_h,
        reserve=reserve,
        entering=(mode != "none"),
        mode=mode,
        leaving=leaving.name if leaving is not None else None,
        entering_name=top.name if mode == "swap" else None,
    )


@dataclass
class Frame:
    step: int
    first: int
    offset: int
    abs_scroll: int
    reserve: int
    band_h: int
    entering: bool
    band: List[str]
    effective: int
    mode: str = "none"
    leaving: Optional[str] = None
    entering_name: Optional[str] = None


class Sim:

    def __init__(self, root: Node, viewport_h: int = 320,
                 max_rows_enabled: bool = True, fixed: bool = False):
        assign(root)
        self.root = root
        self.snap = flatten(root)
        self.heights = [n.list_h for n in self.snap]
        self.viewport_h = viewport_h
        self.max_rows_enabled = max_rows_enabled
        self.fixed = fixed
        self.pos = Position()

    def abs_scroll(self) -> int:
        p = self.pos.offset
        for i in range(min(self.pos.first, len(self.heights))):
            p += self.heights[i]
        return p

    def frame(self, step: int, delta: int) -> Frame:
        list_advance(self.pos, self.heights, delta)
        band = sticky_headers(self.snap, self.pos, self.viewport_h,
                              self.max_rows_enabled, fixed=self.fixed)
        a = self.abs_scroll()
        return Frame(step=step, first=self.pos.first, offset=self.pos.offset,
                     abs_scroll=a, reserve=band.reserve, band_h=band.band_h,
                     entering=band.entering, band=band.names,
                     effective=a - band.reserve, mode=band.mode,
                     leaving=band.leaving, entering_name=band.entering_name)

    def scroll(self, steps: int, delta: int = 6) -> List[Frame]:
        frames = [self.frame(0, 0)]
        for s in range(1, steps + 1):
            frames.append(self.frame(s, delta))
        return frames


def deep_chain() -> Node:
    root = Node("root", is_folder=True, expanded=True)
    cur = root
    for nm in ("A", "B", "C", "D"):
        f = Node(nm, is_folder=True, expanded=True)
        cur.children.append(f)
        cur = f
    for i in range(40):
        cur.children.append(Node(f"req-{i}"))
    return root


def sibling_folders() -> Node:
    root = Node("root", is_folder=True, expanded=True)
    for fn in ("fldA", "fldB", "fldC"):
        f = Node(fn, is_folder=True, expanded=True)
        for i in range(2):
            f.children.append(Node(f"{fn[-1].lower()}{i}"))
        root.children.append(f)
    return root


def _print_trace(title: str, frames: List[Frame]) -> None:
    print(f"\n=== {title} ===")
    print(f"{'st':>3} {'first':>5} {'off':>4} {'absS':>5} {'rsrv':>5} "
          f"{'bandH':>5} {'mode':>7} {'dEff':>5}  band")
    prev = None
    for f in frames:
        deff = "" if prev is None else f"{f.effective - prev:+d}"
        band = list(f.band)
        if f.mode == "swap":
            band = band + [f"{f.leaving}>>{f.entering_name}"]
        print(f"{f.step:>3} {f.first:>5} {f.offset:>4} {f.abs_scroll:>5} "
              f"{f.reserve:>5} {f.band_h:>5} {f.mode:>7} "
              f"{deff:>5}  {band}")
        prev = f.effective


if __name__ == "__main__":
    _print_trace("sibling folders -- BEFORE fix (THE JERK)",
                 Sim(sibling_folders(), fixed=False).scroll(40, 6))
    _print_trace("sibling folders -- AFTER fix (push-out, smooth)",
                 Sim(sibling_folders(), fixed=True).scroll(40, 6))
    _print_trace("deep chain -- AFTER fix (descent unchanged, still smooth)",
                 Sim(deep_chain(), fixed=True).scroll(60, 6))
