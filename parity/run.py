#!/usr/bin/env python3
"""Parity harness: run the Rust ribbon and the Go ribbon on the same scenarios and compare.

TUI scenarios run each binary in a pty of a fixed size with a fixed environment, feed the same
keys and mouse input, wait until the screen is idle after each step, and compare the screens
cell by cell (character, fg, bg, bold, italic, underline, reverse, strikethrough, dim). They also
compare the cursor, terminal modes, OSC 52 clipboard writes, kitty graphics images (decoded PNG
pixels, with a tolerance), `ribbon send` replies, the exit code, and the files written
under .ribbon/ (and the fake editor and gh logs).

CLI scenarios run with pipes and compare stdout, stderr, the exit code and the files.

Usage (run with: env -u PYTHONPATH parity/.venv/bin/python parity/run.py ...):
    run.py                     every scenario
    run.py --list              scenario names with their areas
    run.py --only NAME[,NAME]  some scenarios (also shell patterns: 'notes-*')
    run.py --show NAME         print the reference screens of one scenario (Rust only)
    run.py --syntax-lenient    compare foreground colors only outside syntax-colored code, and
                               report syntax color mismatches as a percentage. Go colors code
                               with chroma, not syntect, so this is the normal mode for Go
    run.py --style-lenient     tolerate cells that differ only in style: attributes (bold,
                               italic...) freely, colors on under 3% of a screen, and no row may
                               lose or gain a background or reverse video across half its width;
                               text, cursor, modes, images and files still compare exactly. Go
                               draws with ultraviolet styles, so this is also normal for Go
    run.py --ribbons-strict    compare the ribbon column exactly; by default half-block ribbon cells
                               may differ in color and at their edges, and kitty image pixels by
                               up to 40 levels, because Go uses another rasterizer
    run.py --rust-bin PATH --go-bin PATH --no-build --jobs N --keep --verbose

Exits 0 only when everything matches, apart from scenarios marked `known` (a difference on
purpose, reported as KNOWN). The last thing printed is a JSON summary.
"""
import argparse
import base64
import concurrent.futures
import fcntl
import fnmatch
import json
import multiprocessing
import os
import pty
import re
import select
import shutil
import signal
import struct
import subprocess
import sys
import tempfile
import termios
import time
import zlib

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)

import pyte  # noqa: E402
from wcwidth import wcwidth  # noqa: E402
import fixtures  # noqa: E402
import scenarios as scenario_data  # noqa: E402

RUST_DIR = os.environ.get("RIBBON_DIFF") or os.path.join(os.path.dirname(os.path.dirname(HERE)), "ribbon-diff")
GO_DIR = os.path.dirname(HERE)
DEFAULT_RUST = os.path.join(RUST_DIR, "target/release/ribbon")
DEFAULT_GO = os.path.join(GO_DIR, "ribbon-go")

AREAS = ["model", "render", "ribbons-images", "syntax", "keys-navigation", "files-search", "select-copy",
         "notes-claude", "definitions-history", "github-pr", "review-tour-coverage", "cli", "config"]

# Colors the fake terminal reports (OSC 10, 11, 4;1, 4;2, 4;4).
TERM_COLORS = {
    "10": "rgb:cdcd/d6d6/f4f4",
    "11": "rgb:1e1e/1e1e/2e2e",
    "4;1": "rgb:f3f3/8b8b/a8a8",
    "4;2": "rgb:a6a6/e3e3/a1a1",
    "4;4": "rgb:8989/b4b4/fafa",
}
CELL_W, CELL_H = 10, 20
ID_PATTERN = re.compile(r"\bn1[6-9]\d{11}\b")

KEYS = {
    "esc": b"\x1b", "esc-u": b"\x1b[27u", "enter": b"\r", "tab": b"\t", "backtab": b"\x1b[Z", "backspace": b"\x7f",
    "up": b"\x1b[A", "down": b"\x1b[B", "right": b"\x1b[C", "left": b"\x1b[D",
    "shift-up": b"\x1b[1;2A", "shift-down": b"\x1b[1;2B",
    "pageup": b"\x1b[5~", "pagedown": b"\x1b[6~", "home": b"\x1b[H", "end": b"\x1b[F",
    "f1": b"\x1bOP", "space": b" ", "shift-space": b"\x1b[32;2u", "shift-enter": b"\x1b[13;2u",
    "alt-enter": b"\x1b\r", "ctrl-j": b"\n", "ctrl-p": b"\x10", "ctrl-o": b"\x0f", "ctrl-d": b"\x04",
    "ctrl-u": b"\x15", "ctrl-c": b"\x03", "alt-n": b"\x1bn", "delete": b"\x1b[3~",
}
BUTTONS = {"left": 0, "middle": 1, "right": 2}
MODS = {"shift": 4, "alt": 8, "ctrl": 16}


# ------------------------------------------------------------------ terminal emulation


class DimScreen(pyte.Screen):
    """A pyte screen that also keeps dim, blink and hidden (SGR 2, 5, 8). pyte drops them, so
    they ride in the `blink` field as a string such as "dim" or "blink+dim"."""

    def __init__(self, columns, lines):
        super().__init__(columns, lines)
        self._extra = {"dim": False, "blink": False, "hidden": False}

    def reset(self):
        super().reset()
        self._extra = {"dim": False, "blink": False, "hidden": False}
        self._saved_main = None

    def set_mode(self, *modes, **kwargs):
        # The alternate screen (1049, 1047, 47), which pyte does not have.
        if kwargs.get("private") and any(m in (1049, 1047, 47) for m in modes):
            if getattr(self, "_saved_main", None) is None:
                lines = {y: dict(line) for y, line in self.buffer.items()}
                self._saved_main = (lines, self.cursor.x, self.cursor.y)
            self.erase_in_display(2)
            modes = tuple(m for m in modes if m not in (1049, 1047, 47))
            if not modes:
                return
        super().set_mode(*modes, **kwargs)

    def reset_mode(self, *modes, **kwargs):
        if kwargs.get("private") and any(m in (1049, 1047, 47) for m in modes):
            saved = getattr(self, "_saved_main", None)
            self.erase_in_display(2)
            if saved is not None:
                lines, x, y = saved
                for row, line in lines.items():
                    self.buffer[row].update(line)
                self.cursor.x, self.cursor.y = x, y
                self._saved_main = None
            modes = tuple(m for m in modes if m not in (1049, 1047, 47))
            if not modes:
                return
        super().reset_mode(*modes, **kwargs)

    # xterm (TERM=xterm-256color has bce) fills the cells that ICH and DCH open with the current
    # background, as erasing does; pyte leaves them blank.
    def cursor_forward_tab(self, count=None):
        for _ in range(count or 1):
            self.tab()

    def cursor_back_tab(self, count=None):
        for _ in range(count or 1):
            self.cursor.x = max([stop for stop in self.tabstops if stop < self.cursor.x], default=0)

    def insert_characters(self, count=None):
        super().insert_characters(count)
        line = self.buffer[self.cursor.y]
        for x in range(self.cursor.x, min(self.cursor.x + (count or 1), self.columns)):
            line[x] = self.cursor.attrs

    def delete_characters(self, count=None):
        super().delete_characters(count)
        line = self.buffer[self.cursor.y]
        for x in range(max(self.columns - (count or 1), self.cursor.x), self.columns):
            line[x] = self.cursor.attrs

    def select_graphic_rendition(self, *attrs, **kwargs):
        kwargs.pop("private", None)
        values = list(attrs)
        i = 0
        while i < len(values):
            a = values[i]
            if a == 0:
                self._extra = {"dim": False, "blink": False, "hidden": False}
            elif a == 2:
                self._extra["dim"] = True
            elif a == 22:
                self._extra["dim"] = False
            elif a in (5, 6):
                self._extra["blink"] = True
            elif a == 25:
                self._extra["blink"] = False
            elif a == 8:
                self._extra["hidden"] = True
            elif a == 28:
                self._extra["hidden"] = False
            elif a in (38, 48, 58):
                if i + 1 < len(values) and values[i + 1] == 5:
                    i += 2
                elif i + 1 < len(values) and values[i + 1] == 2:
                    i += 4
            i += 1
        if not attrs:
            self._extra = {"dim": False, "blink": False, "hidden": False}
        super().select_graphic_rendition(*attrs)
        extra = "+".join(k for k in ("blink", "dim", "hidden") if self._extra[k])
        self.cursor.attrs = self.cursor.attrs._replace(blink=extra)


class TabStream(pyte.ByteStream):
    """pyte with the tab moves it lacks: CHT (CSI I) and CBT (CSI Z), which xterm has and Go's
    renderer uses to move along a row."""
    csi = {**pyte.ByteStream.csi, "I": "cursor_forward_tab", "Z": "cursor_back_tab"}


class Emulator:
    """Feeds terminal output to pyte. Takes out what pyte does not handle (APC kitty graphics,
    OSC, DCS, CSI with < > = and kitty keyboard CSI u) and keeps those as events. Answers the
    queries ribbon sends, as the given profile says."""

    def __init__(self, cols, rows, profile):
        self.screen = DimScreen(cols, rows)
        self.stream = TabStream(self.screen)
        self.pending = b""
        self.profile = profile
        self.replies = []
        self.clipboard = []
        self.images = []
        self.kitty_partial = None
        self.modes = {}
        self.kbd = []
        self.leaks = []

    def _text(self, data):
        if data:
            self.stream.feed(bytes(data))

    def feed(self, data):
        data = self.pending + data
        n = len(data)
        i = 0
        text = bytearray()
        while i < n:
            b = data[i]
            if b != 0x1b:
                text.append(b)
                i += 1
                continue
            if i + 1 >= n:
                break
            c = data[i + 1]
            if c in (0x5f, 0x50, 0x5d, 0x5e):  # _ P ] ^
                end_st = data.find(b"\x1b\\", i + 2)
                end_bel = data.find(b"\x07", i + 2) if c == 0x5d else -1
                ends = [e for e in (end_st, end_bel) if e >= 0]
                if not ends:
                    break
                end = min(ends)
                payload = data[i + 2:end]
                term_len = 1 if end == end_bel else 2
                self._text(text)
                text = bytearray()
                self._string_sequence(c, payload)
                i = end + term_len
            elif c == 0x5b:  # [
                j = i + 2
                while j < n and not (0x40 <= data[j] <= 0x7e):
                    j += 1
                if j >= n:
                    break
                params = data[i + 2:j]
                final = data[j]
                seq = data[i:j + 1]
                if params[:1] in (b"<", b">", b"=") or final == 0x75:
                    self._keyboard(params, final)
                elif b"$" in params:
                    pass  # DECRQM and other requests pyte does not know: no reply, as an old terminal
                elif final == 0x63 and params in (b"", b"0"):  # DA1
                    self.replies.append(b"\x1b[?62;22c")
                elif final == 0x6e and params == b"6":  # cursor position report
                    self._text(text)
                    text = bytearray()
                    self.replies.append(f"\x1b[{self.screen.cursor.y + 1};{self.screen.cursor.x + 1}R".encode())
                else:
                    if params.startswith(b"?") and final in (0x68, 0x6c):
                        for mode in params[1:].split(b";"):
                            self.modes[mode.decode()] = final == 0x68
                    text += seq
                i = j + 1
            else:
                text += data[i:i + 2]
                i += 2
        self.pending = data[i:]
        self._text(text)

    def _keyboard(self, params, final):
        if params.startswith(b">") and final == 0x75:
            self.kbd.append(params[1:].decode() or "0")
        elif params.startswith(b"<") and final == 0x75:
            count = int(params[1:] or b"1")
            for _ in range(count):
                if self.kbd:
                    self.kbd.pop()
        elif params.startswith(b"=") and final == 0x75:
            if self.kbd:
                self.kbd[-1] = params[1:].decode()

    def _string_sequence(self, kind, payload):
        if kind == 0x5d:  # OSC
            text = payload.decode("utf-8", "replace")
            number, _, rest = text.partition(";")
            if number == "52":
                _, _, data = rest.partition(";")
                try:
                    decoded = base64.b64decode(data).decode("utf-8", "replace")
                except Exception:
                    decoded = "<bad base64> " + data
                self.clipboard.append(decoded)
            elif number in ("10", "11") and rest == "?":
                if self.profile in ("colors", "kitty"):
                    self.replies.append(f"\x1b]{number};{TERM_COLORS[number]}\x1b\\".encode())
            elif number == "4" and rest.endswith(";?"):
                index = rest[:-2]
                if self.profile in ("colors", "kitty") and f"4;{index}" in TERM_COLORS:
                    self.replies.append(f"\x1b]4;{index};{TERM_COLORS['4;' + index]}\x1b\\".encode())
            return
        if kind == 0x5f and payload.startswith(b"G"):  # kitty graphics
            control, _, data = payload[1:].partition(b";")
            params = dict(p.split("=", 1) for p in control.decode().split(",") if "=" in p)
            action = params.get("a", "t" if self.kitty_partial is None else None)
            if params.get("a") == "q":
                if self.profile == "kitty":
                    self.replies.append(f"\x1b_Gi={params.get('i', '0')};OK\x1b\\".encode())
                return
            if self.kitty_partial is not None and "a" not in params:
                self.kitty_partial["data"] += data
                if params.get("m", "0") == "0":
                    self._finish_image()
                return
            if action in ("T", "t", "p"):
                shown = {k: v for k, v in params.items() if k != "m"}
                self.kitty_partial = {"kind": "place", "params": shown, "at": (self.screen.cursor.x, self.screen.cursor.y), "data": data}
                if params.get("m", "0") == "0":
                    self._finish_image()
            else:
                self.images.append({"kind": "delete" if action == "d" else action, "params": params})
            return
        self.leaks.append(payload[:40])

    def _finish_image(self):
        image = self.kitty_partial
        self.kitty_partial = None
        try:
            png = base64.b64decode(image.pop("data"))
            image["image"] = decode_png(png) if image["params"].get("f") == "100" else ("raw", len(png))
        except Exception as error:  # a broken payload is a difference to report, not a crash
            image["image"] = ("error", str(error))
        self.images.append(image)

    def snapshot(self):
        screen = self.screen
        cells = []
        for y in range(screen.lines):
            line = screen.buffer[y]
            row = []
            for x in range(screen.columns):
                cell = tuple(line[x])
                # A terminal clears both halves of a wide character when one is overwritten; pyte
                # keeps the empty second half, so show it as the blank it is.
                if cell[0] == "" and (x == 0 or wcwidth(line[x - 1].data) != 2):
                    cell = (" ",) + cell[1:]
                # Erased cells carry pyte's False in the extra field, drawn ones a string.
                row.append(cell[:8] + (cell[8] or "",))
            cells.append(row)
        return {
            "cells": cells,
            "cursor": (screen.cursor.x, screen.cursor.y, bool(screen.cursor.hidden)),
            # Go's renderer turns autowrap (7) off to draw the last column, then on again.
            "modes": {k: v for k, v in self.modes.items() if (k, v) != ("7", True)},
            "kbd": list(self.kbd),
        }


def decode_png(data):
    """(width, height, rgba bytes) for an 8-bit, not interlaced PNG."""
    if data[:8] != b"\x89PNG\r\n\x1a\n":
        raise ValueError("not a PNG")
    pos = 8
    idat = b""
    palette = None
    trns = None
    while pos < len(data):
        length = struct.unpack(">I", data[pos:pos + 4])[0]
        kind = data[pos + 4:pos + 8]
        body = data[pos + 8:pos + 8 + length]
        pos += 12 + length
        if kind == b"IHDR":
            width, height, depth, color, _, _, interlace = struct.unpack(">IIBBBBB", body)
        elif kind == b"PLTE":
            palette = body
        elif kind == b"tRNS":
            trns = body
        elif kind == b"IDAT":
            idat += body
    if depth != 8 or interlace:
        raise ValueError(f"PNG depth {depth}, interlace {interlace} not supported")
    channels = {0: 1, 2: 3, 3: 1, 4: 2, 6: 4}[color]
    raw = zlib.decompress(idat)
    stride = width * channels
    out = bytearray()
    previous = bytearray(stride)
    for y in range(height):
        start = y * (stride + 1)
        kind = raw[start]
        row = bytearray(raw[start + 1:start + 1 + stride])
        for x in range(stride):
            left = row[x - channels] if x >= channels else 0
            up = previous[x]
            corner = previous[x - channels] if x >= channels else 0
            if kind == 1:
                row[x] = (row[x] + left) & 255
            elif kind == 2:
                row[x] = (row[x] + up) & 255
            elif kind == 3:
                row[x] = (row[x] + ((left + up) >> 1)) & 255
            elif kind == 4:
                p = left + up - corner
                pa, pb, pc = abs(p - left), abs(p - up), abs(p - corner)
                pred = left if pa <= pb and pa <= pc else (up if pb <= pc else corner)
                row[x] = (row[x] + pred) & 255
        previous = row
        for x in range(width):
            px = row[x * channels:(x + 1) * channels]
            if color == 6:
                out += px
            elif color == 2:
                out += px + b"\xff"
            elif color == 0:
                out += bytes((px[0], px[0], px[0], 255))
            elif color == 4:
                out += bytes((px[0], px[0], px[0], px[1]))
            elif color == 3:
                i = px[0]
                alpha = trns[i] if trns and i < len(trns) else 255
                out += palette[i * 3:i * 3 + 3] + bytes((alpha,))
    return ("png", width, height, bytes(out))


# ------------------------------------------------------------------ running one binary


def encode_mouse(step):
    kind = step["mouse"]
    x, y = step["x"], step["y"]
    mods = sum(MODS[m] for m in step.get("mods", ()))
    code = BUTTONS[step.get("button", "left")] + mods
    if kind.startswith("wheel"):
        base = {"wheel_up": 64, "wheel_down": 65, "wheel_left": 66, "wheel_right": 67}[kind]
        return [f"\x1b[<{base + mods};{x};{y}M".encode()]
    if kind == "press":
        return [f"\x1b[<{code};{x};{y}M".encode()]
    if kind == "release":
        return [f"\x1b[<{code};{x};{y}m".encode()]
    if kind == "drag":
        return [f"\x1b[<{code + 32};{x};{y}M".encode()]
    if kind == "move":
        return [f"\x1b[<{35 + mods};{x};{y}M".encode()]
    if kind == "click":
        return [f"\x1b[<{code};{x};{y}M".encode(), f"\x1b[<{code};{x};{y}m".encode()]
    raise ValueError(f"unknown mouse step {kind}")


def substitute(argv, binary):
    return [a.replace("{bin}", binary) for a in argv]


class Run:
    """The result of one binary on one scenario."""

    def __init__(self):
        self.snapshots = []
        self.exit_code = None
        self.stdout = ""
        self.stderr = ""
        self.files = {}
        self.leaks = []
        self.raw_len = 0


def run_tui(scenario, binary, repo, env, run):
    cols, rows = scenario.get("size", (140, 36))
    argv = substitute(scenario["cmd"], binary) if "cmd" in scenario else [binary] + list(scenario.get("args", []))
    pid, fd = pty.fork()
    if pid == 0:
        try:
            fcntl.ioctl(1, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, cols * CELL_W, rows * CELL_H))
            os.chdir(repo)
            os.execvpe(argv[0], argv, env)
        finally:
            os._exit(127)
    emu = Emulator(cols, rows, scenario.get("profile", "colors"))
    state = {"alive": True, "raw": 0}

    def pump(quiet, max_total, min_total=0.0):
        start = time.time()
        last = time.time()
        while True:
            now = time.time()
            if now - start >= max_total:
                return
            if now - last >= quiet and now - start >= min_total:
                return
            if not state["alive"]:
                return
            r, _, _ = select.select([fd], [], [], 0.02)
            if r:
                try:
                    data = os.read(fd, 65536)
                except OSError:
                    state["alive"] = False
                    return
                if not data:
                    state["alive"] = False
                    return
                state["raw"] += len(data)
                emu.feed(data)
                if emu.replies:
                    for reply in emu.replies:
                        try:
                            os.write(fd, reply)
                        except OSError:
                            pass
                    emu.replies = []
                last = time.time()

    def write(data):
        if not state["alive"]:
            return
        try:
            os.write(fd, data)
        except OSError:
            state["alive"] = False

    clip_seen = 0
    image_seen = 0

    def snap(extra=None):
        nonlocal clip_seen, image_seen
        shot = emu.snapshot()
        shot["clipboard"] = emu.clipboard[clip_seen:]
        shot["images"] = emu.images[image_seen:]
        clip_seen, image_seen = len(emu.clipboard), len(emu.images)
        if extra:
            shot.update(extra)
        run.snapshots.append(shot)

    first_quiet = scenario.get("first_quiet", 0.7)
    pump(first_quiet, 12.0, scenario.get("first_wait", 1.0))
    snap({"step": "start"})
    quiet = scenario.get("quiet", 0.3)
    for index, step in enumerate(scenario.get("steps", [])):
        extra = {"step": index}
        step_quiet = step.get("quiet", quiet)
        if "keys" in step:
            write(step["keys"].encode())
        elif "key" in step:
            names = step["key"] if isinstance(step["key"], list) else [step["key"]]
            for name in names:
                write(KEYS[name])
                pump(0.08, 0.5, 0.05)
        elif "mouse" in step:
            for chunk in encode_mouse(step):
                write(chunk)
                pump(0.05, 0.3, 0.03)
        elif "paste" in step:
            write(b"\x1b[200~" + step["paste"].encode() + b"\x1b[201~")
        elif "send" in step:
            result = subprocess.run([binary, "send", *step["send"]], cwd=repo, env=env, capture_output=True,
                                    stdin=subprocess.DEVNULL, timeout=15)
            extra["send"] = {"stdout": normalize(result.stdout.decode("utf-8", "replace")),
                             "stderr": normalize(result.stderr.decode("utf-8", "replace")), "code": result.returncode}
        elif "sleep" in step:
            pump(step["sleep"], step["sleep"], step["sleep"])
        elif "resize" in step:
            cols, rows = step["resize"]
            fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, cols * CELL_W, rows * CELL_H))
            emu.screen.resize(rows, cols)
        elif "write" in step:
            path = os.path.join(repo, step["write"])
            os.makedirs(os.path.dirname(path), exist_ok=True)
            with open(path, "w") as f:
                f.write(step["text"])
        elif "shell" in step:
            subprocess.run(step["shell"], shell=True, cwd=repo, env=env, capture_output=True, timeout=15)
        pump(step_quiet, step.get("max", 6.0), step.get("min", 0.15))
        if step.get("snap", True):
            snap(extra)
    quit_keys = scenario.get("quit", "q")
    # Esc first closes a list, box or prompt left open, so the quit key is not typed into it.
    for _ in range(3):
        if not (state["alive"] and quit_keys):
            break
        write(KEYS["esc"])
        pump(0.15, 0.6, 0.1)
        write(quit_keys.encode())
        deadline = time.time() + 2
        while state["alive"] and time.time() < deadline:
            pump(0.2, 0.5)
    code = None
    for _ in range(100):
        done, status = os.waitpid(pid, os.WNOHANG)
        if done:
            code = os.waitstatus_to_exitcode(status)
            break
        if not state["alive"] and quit_keys is None:
            pass
        time.sleep(0.03)
    if code is None:
        try:
            os.kill(pid, signal.SIGKILL)
            os.waitpid(pid, 0)
        except OSError:
            pass
        code = "killed" if quit_keys else "running"
    try:
        os.close(fd)
    except OSError:
        pass
    # The screen after exit: what ribbon left behind on the main screen, and the modes it reset.
    snap({"step": "exit"})
    run.exit_code = code
    run.leaks = emu.leaks
    run.raw_len = state["raw"]


def run_cli(scenario, binary, repo, env, run):
    argv = substitute(scenario["cmd"], binary) if "cmd" in scenario else [binary] + list(scenario.get("args", []))
    stdin = subprocess.DEVNULL
    if "stdin" in scenario:
        stdin = open(os.path.join(os.path.dirname(repo), scenario["stdin"]), "rb")
    try:
        result = subprocess.run(argv, cwd=repo, env=env, stdin=stdin, capture_output=True, timeout=scenario.get("timeout", 20))
        run.stdout = normalize(result.stdout.decode("utf-8", "replace"))
        run.stderr = normalize(result.stderr.decode("utf-8", "replace"))
        run.exit_code = result.returncode
    except subprocess.TimeoutExpired:
        run.exit_code = "timeout"
    finally:
        if stdin is not subprocess.DEVNULL:
            stdin.close()


TIME_PATTERN = re.compile(r'("at": )1[6-9]\d{8}\b')


def normalize(text):
    """Note ids and times that come from the clock."""
    return TIME_PATTERN.sub(r"\1<TIME>", ID_PATTERN.sub("n<ID>", text))


def collect_files(repo, log_dir):
    files = {}
    for root in [os.path.join(repo, ".ribbon"), log_dir]:
        if not os.path.isdir(root):
            continue
        for directory, _, names in os.walk(root):
            for name in names:
                path = os.path.join(directory, name)
                if name.endswith(".sock") or not os.path.isfile(path):
                    continue
                label = os.path.relpath(path, os.path.dirname(repo))
                with open(path, "rb") as f:
                    files[label] = normalize(f.read().decode("utf-8", "replace"))
    return files


def write_tools(base):
    """The fake gh and editor, first on PATH."""
    bindir = os.path.join(base, "bin")
    os.makedirs(bindir, exist_ok=True)
    gh = os.path.join(bindir, "gh")
    with open(gh, "w") as f:
        f.write(f"#!{sys.executable}\n" + FAKE_GH)
    editor = os.path.join(bindir, "fake-editor")
    with open(editor, "w") as f:
        f.write('#!/bin/sh\necho "$@" >> "$PARITY_LOG/editor.log"\n')
    for path in (gh, editor):
        os.chmod(path, 0o755)
    return bindir


FAKE_GH = r'''"""A fake gh for the parity tests: canned answers, and a log of every call."""
import json, os, sys
args = sys.argv[1:]
log = os.path.join(os.environ["PARITY_LOG"], "gh.log")
stdin = sys.stdin.read() if "--input" in args else ""
with open(log, "a") as f:
    f.write(json.dumps({"args": args, "stdin": json.loads(stdin) if stdin.strip() else None}, sort_keys=True) + "\n")
try:
    data = json.load(open(os.environ.get("PARITY_GH", "/nonexistent")))
except OSError:
    print("gh: not logged in", file=sys.stderr); sys.exit(1)
if args[:2] == ["pr", "view"]:
    which = args[2] if len(args) > 2 and not args[2].startswith("--") else None
    if which is None and os.environ.get("PARITY_GH_NO_BRANCH_PR"):
        print('no pull requests found for branch "feature/retry"', file=sys.stderr); sys.exit(1)
    pr = data["pr"]
    if which not in (None, str(pr["number"]), pr["url"]):
        print(f"GraphQL: Could not resolve to a PullRequest with the number of {which}.", file=sys.stderr); sys.exit(1)
    print(json.dumps(pr))
elif args[:2] == ["pr", "list"]:
    print(json.dumps(data["list"] if not os.environ.get("PARITY_GH_EMPTY_LIST") else []))
elif args[:2] == ["pr", "checks"]:
    print(json.dumps(data["checks"])); sys.exit(1)
elif args[:1] == ["api"]:
    if os.environ.get("PARITY_GH_REFUSE"):
        print(json.dumps({"message": "Validation Failed", "errors": ["line must be part of the diff"]})); sys.exit(1)
    print(json.dumps({"html_url": data["pr"]["url"] + "#review-1"}))
else:
    print("fake gh: unknown command " + " ".join(args), file=sys.stderr); sys.exit(1)
'''


def scenario_env(scenario, home, log_dir, bindir, workfix, syntax_off):
    git_dir = os.path.dirname(shutil.which("git"))
    env = {
        "PATH": f"{bindir}:{git_dir}:/usr/bin:/bin:/usr/sbin:/sbin",
        "HOME": home,
        "TERM": "xterm-256color",
        "COLORTERM": "truecolor",
        "TZ": "UTC",
        "LANG": "en_US.UTF-8",
        "LC_ALL": "en_US.UTF-8",
        "SSH_TTY": "/dev/ttys999",
        "GIT_CONFIG_NOSYSTEM": "1",
        "GIT_TERMINAL_PROMPT": "0",
        "GIT_PAGER": "cat",
        "VISUAL": os.path.join(bindir, "fake-editor"),
        "EDITOR": os.path.join(bindir, "fake-editor"),
        "PARITY_LOG": log_dir,
        "PARITY_GH": os.path.join(workfix, "pr-gh.json"),
        "USER": "parity",
    }
    if syntax_off:
        env["RIBBON_NO_SYNTAX"] = "1"
    for key, value in scenario.get("env", {}).items():
        if value is None:
            env.pop(key, None)
        else:
            env[key] = value
    return env


def run_one(scenario, binary, fixture_base, work, bindir, syntax_off=False):
    """Run one binary on a fresh copy of the scenario's fixture, at the same path every time."""
    fixture = scenario.get("fixture", "basic")
    if os.path.exists(work):
        shutil.rmtree(work)
    os.makedirs(work)
    workfix = os.path.join(work, "f")
    shutil.copytree(os.path.join(fixture_base, fixture), workfix, symlinks=True)
    repo = os.path.join(workfix, "repo")
    home = os.path.join(work, "home")
    log_dir = os.path.join(work, "log")
    os.makedirs(home)
    os.makedirs(log_dir)
    for overlay in scenario.get("overlays", []):
        fixtures.apply_overlay(overlay, repo, home, workfix)
    if scenario.get("cwd"):
        repo_cwd = os.path.join(repo, scenario["cwd"])
    else:
        repo_cwd = repo
    env = scenario_env(scenario, home, log_dir, bindir, workfix, syntax_off)
    run = Run()
    if scenario.get("kind", "tui") == "tui":
        run_tui(scenario, binary, repo_cwd, env, run)
    else:
        run_cli(scenario, binary, repo_cwd, env, run)
    run.files = collect_files(repo, log_dir)
    return run


# ------------------------------------------------------------------ comparing


TEXT_FIELDS = ("char", "fg", "bg", "bold", "italic", "underline", "strike", "reverse", "extra")


def cell_fields(cell):
    # pyte Char: data, fg, bg, bold, italics, underscore, strikethrough, reverse, blink
    return dict(zip(TEXT_FIELDS, cell))


def row_text(row):
    return "".join(c[0] for c in row)


def masked_columns(row_r, row_g, masks):
    columns = set()
    for pattern in masks:
        for row in (row_r, row_g):
            text = ""
            positions = []
            for x, cell in enumerate(row):
                for ch in cell[0]:
                    text += ch
                    positions.append(x)
            for match in re.finditer(pattern, text):
                for k in range(match.start(), match.end()):
                    if k < len(positions):
                        columns.add(positions[k])
    return columns


HALF_BLOCK = "▀"


def is_ribbon_cell(a, b):
    """True when both cells are half-block ribbon cells or blanks next to them."""
    chars = {a[0] if a else " ", b[0] if b else " "}
    return HALF_BLOCK in chars and chars <= {HALF_BLOCK, " "}


def count_half_blocks(rows):
    return sum(1 for row in rows for cell in row if cell[0] == HALF_BLOCK)


def cell_diffs(shot_r, shot_g, masks, loose_ribbons=False):
    """[(y, x, rust cell, go cell)] for the cells that differ. With loose_ribbons, half-block
    ribbon cells may differ in color and at their edges: Go draws the ribbons with a different
    rasterizer, so its anti-aliased edges land a little differently."""
    diffs = []
    rows_r, rows_g = shot_r["cells"], shot_g["cells"]
    for y in range(max(len(rows_r), len(rows_g))):
        row_r = rows_r[y] if y < len(rows_r) else []
        row_g = rows_g[y] if y < len(rows_g) else []
        skip = masked_columns(row_r, row_g, masks) if masks else ()
        for x in range(max(len(row_r), len(row_g))):
            if x in skip:
                continue
            a = row_r[x] if x < len(row_r) else None
            b = row_g[x] if x < len(row_g) else None
            if a != b and not (loose_ribbons and is_ribbon_cell(a, b)):
                diffs.append((y, x, a, b))
    return diffs


def style_split(diffs, shot, options, label):
    """With --style-lenient: (diffs that still count, problems). A cell that differs only in
    style is tolerated, unless more than STYLE_SHARE of the screen differs in color, or one row
    differs in background or reverse video across more than half its width (a lost highlight). Tolerated cells come
    back as a problem marked "style_only", which does not fail the scenario."""
    if not options.style_lenient:
        return diffs, []
    style = [d for d in diffs if d[2] and d[3] and d[2][0] == d[3][0]]
    rest = [d for d in diffs if not (d[2] and d[3] and d[2][0] == d[3][0])]
    if not style:
        return rest, []
    rows = shot["cells"]
    total = sum(len(r) for r in rows) or 1
    width = max((len(r) for r in rows), default=1)
    # Bold, italic and the like may differ freely. Colors may differ on a few cells. A highlight
    # is a background or reverse video: losing one along a row still fails.
    colored = 0
    per_row = {}
    for y, _, ca, cb in style:
        fa, fb = cell_fields(ca), cell_fields(cb)
        colored += fa["fg"] != fb["fg"] or fa["bg"] != fb["bg"] or fa["reverse"] != fb["reverse"]
        if fa["bg"] != fb["bg"] or fa["reverse"] != fb["reverse"]:
            per_row[y] = per_row.get(y, 0) + 1
    wide = [y for y, n in per_row.items() if n > width // 2]
    y, x, ca, cb = style[0]
    what = f"{label}: {len(style)} cells differ in style only ({100 * len(style) / total:.1f}%), first row {y} col {x}: rust {describe_cell(ca)} | go {describe_cell(cb)}"
    if colored > STYLE_SHARE * total or wide:
        return rest + style, []
    return rest, [{"what": what, "style_only": True}]


STYLE_SHARE = 0.03


def describe_cell(cell):
    if cell is None:
        return "(none)"
    f = cell_fields(cell)
    attrs = [name for name in ("bold", "italic", "underline", "strike", "reverse") if f[name]]
    if f["extra"]:
        attrs.append(f["extra"])
    return f"{f['char']!r} fg={f['fg']} bg={f['bg']}" + (" " + ",".join(attrs) if attrs else "")


def compare_images(images_r, images_g, tol, frac):
    # How many frames a screen takes depends on how background results (blame, colors) are
    # grouped into redraws, so with different counts only the image left on screen counts.
    if len(images_r) != len(images_g):
        if not images_r or not images_g:
            return f"kitty images: rust sent {len(images_r)} ({kinds(images_r)}), go sent {len(images_g)} ({kinds(images_g)})"
        images_r, images_g = images_r[-1:], images_g[-1:]
    for k, (a, b) in enumerate(zip(images_r, images_g)):
        if a["kind"] != b["kind"]:
            return f"kitty image {k}: rust {a['kind']}, go {b['kind']}"
        if a["params"] != b["params"]:
            return f"kitty image {k}: params rust {a['params']} go {b['params']}"
        if a.get("at") != b.get("at"):
            return f"kitty image {k}: placed at rust {a.get('at')} go {b.get('at')} (column, row; 0-based)"
        ia, ib = a.get("image"), b.get("image")
        if ia is None and ib is None:
            continue
        if ia[0] != "png" or ib[0] != "png":
            if ia != ib:
                return f"kitty image {k}: rust {ia[:2]} go {ib[:2]}"
            continue
        if ia[1:3] != ib[1:3]:
            return f"kitty image {k}: size rust {ia[1]}x{ia[2]} go {ib[1]}x{ib[2]}"
        pa, pb = ia[3], ib[3]
        width = ia[1]
        bad = 0
        worst = 0
        first = None
        for p in range(0, len(pa), 4):
            d = max(abs(pa[p + c] - pb[p + c]) for c in range(4))
            if d > tol:
                bad += 1
                if first is None:
                    first = (p // 4 % width, p // 4 // width, tuple(pa[p:p + 4]), tuple(pb[p:p + 4]))
            worst = max(worst, d)
        total = len(pa) // 4
        if bad > frac * total:
            return (f"kitty image {k}: {bad} of {total} pixels differ by more than {tol} (max {worst}); first at "
                    f"x={first[0]} y={first[1]}: rust rgba{first[2]} go rgba{first[3]}")
    return None


def kinds(images):
    return ", ".join(i["kind"] for i in images) or "none"


# Key hints only Go shows, for keys Rust does not have. They are taken out of Go's rows
# before the comparison, and the end of such a row is not compared: Rust shows more there.
GO_ONLY_HINTS = ["E explain  ", "  a ? E on this stop"]


def drop_go_only_hints(a, b):
    """The Rust and Go screens with the Go-only key hints taken out of Go's rows."""
    rows_r, rows_g = [list(r) for r in a["cells"]], [list(r) for r in b["cells"]]
    for y, row in enumerate(rows_g):
        for hint in GO_ONLY_HINTS:
            at = row_text(row).find(hint)
            if at < 0 or not row:
                continue
            blank = row[-1]
            row[at:at + len(hint)] = []
            row.extend([blank] * len(hint))
            tail = len(row) - len(hint)
            if y < len(rows_r):
                rows_r[y][tail:] = [blank] * (len(rows_r[y]) - tail)
            row[tail:] = [blank] * (len(row) - tail)
    return dict(a, cells=rows_r), dict(b, cells=rows_g)


def compare_snapshot(index, a, b, masks, options):
    """A list of difference descriptions for one screen."""
    a, b = drop_go_only_hints(a, b)
    step = a.get("step")
    label = f"screen {index} (" + ("at start" if step == "start" else "after exit" if step == "exit" else f"after step {step}") + ")"
    loose = not options.ribbons_strict
    diffs, problems = style_split(cell_diffs(a, b, masks, loose), a, options, label)
    if loose:
        # Edge cells may come and go, but the ribbons must still be there in about the same amount.
        na, nb = count_half_blocks(a["cells"]), count_half_blocks(b["cells"])
        if abs(na - nb) > 4 + na // 4:
            problems.append({"what": f"{label}: rust drew {na} half-block ribbon cells, go {nb}"})
    if diffs:
        y = diffs[0][0]
        row_diffs = [d for d in diffs if d[0] == y][:6]
        detail = "; ".join(f"col {x}: rust {describe_cell(ca)} | go {describe_cell(cb)}" for _, x, ca, cb in row_diffs)
        row_r = row_text(a["cells"][y]) if y < len(a["cells"]) else ""
        row_g = row_text(b["cells"][y]) if y < len(b["cells"]) else ""
        only_fg = all(ca and cb and ca[0] == cb[0] and ca[2:3] == cb[2:3] and ca[5:] == cb[5:] and ca[3] == cb[3]
                      for _, _, ca, cb in diffs)
        counts = {}
        for d in diffs:
            counts[d[0]] = counts.get(d[0], 0) + 1
        rows = ", ".join(f"{r}:{n}" for r, n in sorted(counts.items())[:12])
        problems.append({
            "what": f"{label}: {len(diffs)} cells differ (rows {rows}), first on row {y}: {detail}",
            "rust_row": row_r, "go_row": row_g, "row": y, "cells": len(diffs), "only_fg_italic": only_fg,
        })
    if a["cursor"] != b["cursor"] and not (a["cursor"][2] and b["cursor"][2]):
        problems.append({"what": f"{label}: cursor rust {a['cursor']} go {b['cursor']} (x, y, hidden)"})
    if a["modes"] != b["modes"]:
        problems.append({"what": f"{label}: terminal modes rust {a['modes']} go {b['modes']}"})
    if a["kbd"] != b["kbd"]:
        problems.append({"what": f"{label}: kitty keyboard flags stack rust {a['kbd']} go {b['kbd']}"})
    if a["clipboard"] != b["clipboard"]:
        problems.append({"what": f"{label}: clipboard (OSC 52) rust {a['clipboard']!r} go {b['clipboard']!r}"})
    tol = options.pixel_tol if options.pixel_tol is not None else (3 if options.ribbons_strict else 40)
    image_problem = compare_images(a["images"], b["images"], tol, options.pixel_frac)
    if image_problem:
        problems.append({"what": f"{label}: {image_problem}"})
    if a.get("send") != b.get("send"):
        problems.append({"what": f"{label}: ribbon send reply rust {a.get('send')} go {b.get('send')}"})
    return problems


# Spinner frames come from the clock, so one frame is as good as another.
SPINNER = "[⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏]"


def compare_runs(scenario, r, g, options):
    problems = []
    masks = scenario.get("mask", []) + [SPINNER]
    if len(r.snapshots) != len(g.snapshots):
        problems.append({"what": f"rust took {len(r.snapshots)} screens, go {len(g.snapshots)}"})
    for index, (a, b) in enumerate(zip(r.snapshots, g.snapshots)):
        problems += compare_snapshot(index, a, b, masks, options)
    if r.exit_code != g.exit_code:
        problems.append({"what": f"exit code rust {r.exit_code} go {g.exit_code}"})
    if r.stdout != g.stdout:
        problems.append({"what": "stdout differs: " + first_line_diff(r.stdout, g.stdout)})
    if r.stderr != g.stderr:
        problems.append({"what": "stderr differs: " + first_line_diff(r.stderr, g.stderr)})
    for name in sorted(set(r.files) | set(g.files)):
        if r.files.get(name) != g.files.get(name):
            if name not in g.files:
                problems.append({"what": f"file {name}: written by rust only"})
            elif name not in r.files:
                problems.append({"what": f"file {name}: written by go only"})
            else:
                problems.append({"what": f"file {name} differs: " + first_line_diff(r.files[name], g.files[name])})
    if g.leaks:
        problems.append({"what": f"go output has unknown string sequences: {g.leaks[:3]}"})
    return problems


def first_line_diff(a, b):
    la, lb = a.splitlines(), b.splitlines()
    for k in range(max(len(la), len(lb))):
        x = la[k] if k < len(la) else "<end>"
        y = lb[k] if k < len(lb) else "<end>"
        if x != y:
            return f"line {k + 1}: rust {x!r} | go {y!r}"
    return f"rust {a[-80:]!r} | go {b[-80:]!r}"


def syntax_split(scenario, rh, gh, rn, gn, options):
    """Lenient mode: (problems, syntax cells, syntax mismatches). rh/gh ran with syntax off.
    A cell that matched with syntax off and differs only in fg or italic with syntax on is a
    syntax mismatch; any other difference with syntax on is a problem."""
    problems = []
    syntax_cells = 0
    mismatches = 0
    masks = scenario.get("mask", []) + [SPINNER]
    for index, (a_h, b_h, a_n, b_n) in enumerate(zip(rh.snapshots, gh.snapshots, rn.snapshots, gn.snapshots)):
        a_h, b_h = drop_go_only_hints(a_h, b_h)
        a_n, b_n = drop_go_only_hints(a_n, b_n)
        for y in range(min(len(a_n["cells"]), len(a_h["cells"]))):
            for x in range(min(len(a_n["cells"][y]), len(a_h["cells"][y]))):
                c_rh, c_rn = a_h["cells"][y][x], a_n["cells"][y][x]
                in_syntax = c_rh != c_rn
                if not in_syntax and y < len(b_h["cells"]) and y < len(b_n["cells"]) and x < len(b_h["cells"][y]) and x < len(b_n["cells"][y]):
                    in_syntax = b_h["cells"][y][x] != b_n["cells"][y][x]
                if in_syntax:
                    syntax_cells += 1
        rest = []
        for y, x, ca, cb in cell_diffs(a_n, b_n, masks, not options.ribbons_strict):
            matched_plain = (y < len(a_h["cells"]) and y < len(b_h["cells"]) and x < len(a_h["cells"][y])
                             and x < len(b_h["cells"][y]) and a_h["cells"][y][x] == b_h["cells"][y][x])
            fg_only = ca and cb and ca[0] == cb[0] and ca[2] == cb[2] and ca[3] == cb[3] and ca[5:] == cb[5:]
            if matched_plain and fg_only:
                mismatches += 1
            else:
                rest.append((y, x, ca, cb))
        rest, tolerated = style_split(rest, a_n, options, f"screen {index} with syntax colors")
        problems += tolerated
        if rest:
            y = rest[0][0]
            detail = "; ".join(f"col {x}: rust {describe_cell(ca)} | go {describe_cell(cb)}" for yy, x, ca, cb in rest if yy == y)
            problems.append({"what": f"screen {index} with syntax colors: {len(rest)} cells differ outside syntax colors, first on row {y}: {detail}",
                             "rust_row": row_text(a_n["cells"][y]), "go_row": row_text(b_n["cells"][y]), "row": y})
    return problems, syntax_cells, mismatches


def check_expectations(scenario, reference):
    missing = []
    screens = ["\n".join(row_text(row) for row in shot["cells"]) for shot in reference.snapshots]
    extras = []
    for shot in reference.snapshots:
        extras += shot["clipboard"]
        if shot.get("send"):
            extras.append(json.dumps(shot["send"], ensure_ascii=False))
    extras += [f"{name}\n{text}" for name, text in reference.files.items()]
    blob = "\n".join(screens + extras) + reference.stdout + reference.stderr
    for text in scenario.get("expect", []):
        if text not in blob:
            missing.append(text)
    return missing


def check_go_only(scenario, run):
    """Checks for a scenario Rust has no counterpart for: the `expect` texts anywhere, each
    screen's `screens` texts (a leading "!" means the text must not show, a "~" makes it a
    regex over the screen's lines), no row with a
    background color on the first screen when `untinted`, and an exit with 0 and no panic."""
    problems = [f"the Go run does not show {text!r}" for text in check_expectations(scenario, run)]
    for index, texts in scenario.get("screens", {}).items():
        if index >= len(run.snapshots):
            problems.append(f"screen {index}: the Go run took {len(run.snapshots)} screens")
            continue
        screen = "\n".join(row_text(row) for row in run.snapshots[index]["cells"])
        for text in texts:
            wanted = text.lstrip("!")
            found = re.search(wanted[1:], screen, re.M) if wanted.startswith("~") else wanted in screen
            if text.startswith("!") == bool(found):
                problems.append(f"screen {index}: {'shows' if text.startswith('!') else 'does not show'} {wanted!r}")
    if scenario.get("untinted") and run.snapshots:
        tinted = [y for y, row in enumerate(run.snapshots[0]["cells"][:-1]) if any(cell_fields(c)["bg"] != "default" for c in row)]
        if tinted:
            problems.append(f"the first screen: rows {tinted[:5]} have a background color")
    shown = "\n".join(row_text(row) for shot in run.snapshots for row in shot["cells"]) + run.stderr
    if "panic:" in shown or run.exit_code != 0:
        problems.append(f"the Go run exited with {run.exit_code}" + (" after a panic" if "panic:" in shown else ""))
    return problems


def noop_steps(scenario, reference):
    """Input steps after which the Rust screen, clipboard and files looked the same as before:
    a hint that the step may not test anything (some, like a second Esc, are meant to)."""
    quiet = []
    for index in range(1, len(reference.snapshots)):
        before, after = reference.snapshots[index - 1], reference.snapshots[index]
        step = scenario["steps"][after["step"]] if isinstance(after.get("step"), int) else {}
        if not any(k in step for k in ("keys", "key", "mouse", "paste")):
            continue
        if before["cells"] == after["cells"] and before["cursor"] == after["cursor"] and not after["clipboard"] and not after["images"]:
            quiet.append(after["step"])
    return quiet


def evaluate(job):
    """Run one scenario on both binaries (in a worker process). Returns a result dict."""
    scenario, options = job
    work = os.path.join(options.base, "w", scenario["name"])
    bindir = os.path.join(options.base, "bin")
    fixture_base = os.path.join(options.base, "fixtures")
    result = {"name": scenario["name"], "area": scenario["area"], "problems": [], "syntax_cells": 0, "syntax_mismatches": 0,
              "known": scenario.get("known"), "style": []}

    def take(problems):
        result["style"] += [p["what"] for p in problems if p.get("style_only")]
        return [p for p in problems if not p.get("style_only")]

    try:
        tui = scenario.get("kind", "tui") == "tui"
        if scenario.get("go_only"):
            run = run_one(scenario, options.go_bin, fixture_base, work, bindir)
            result["problems"] += [{"what": what} for what in check_go_only(scenario, run)]
            return result
        if options.syntax_lenient and tui:
            rh = run_one(scenario, options.rust_bin, fixture_base, work, bindir, syntax_off=True)
            gh = run_one(scenario, options.go_bin, fixture_base, work, bindir, syntax_off=True)
            result["problems"] += take(compare_runs(scenario, rh, gh, options))
            rn = run_one(scenario, options.rust_bin, fixture_base, work, bindir)
            gn = run_one(scenario, options.go_bin, fixture_base, work, bindir)
            problems, cells, mismatches = syntax_split(scenario, rh, gh, rn, gn, options)
            problems = take(problems)
            if not result["problems"]:
                result["problems"] += problems
            result["syntax_cells"], result["syntax_mismatches"] = cells, mismatches
            reference = rn
        else:
            reference = run_one(scenario, options.rust_bin, fixture_base, work, bindir)
            other = run_one(scenario, options.go_bin, fixture_base, work, bindir)
            result["problems"] += take(compare_runs(scenario, reference, other, options))
        result["noop_steps"] = noop_steps(scenario, reference)
        missing = check_expectations(scenario, reference)
        if missing:
            result["problems"].insert(0, {"what": f"the Rust run does not show {missing!r}: the scenario does not test what it says"})
        if reference.leaks:
            result["problems"].append({"what": f"rust output has unknown string sequences: {reference.leaks[:3]}"})
    except Exception as error:  # report a harness failure as a failing scenario
        import traceback
        result["problems"].append({"what": f"harness error: {error}", "trace": traceback.format_exc()})
    finally:
        if not options.keep and os.path.exists(work):
            shutil.rmtree(work, ignore_errors=True)
    return result


def show(scenario, options):
    work = os.path.join(options.base, "w", scenario["name"])
    run = run_one(scenario, options.rust_bin, os.path.join(options.base, "fixtures"), work, os.path.join(options.base, "bin"))
    for index, shot in enumerate(run.snapshots):
        print(f"--- screen {index} (step {shot.get('step')}) cursor {shot['cursor']}")
        for y, row in enumerate(shot["cells"]):
            print(f"{y:2d}|{row_text(row)}")
        if shot["clipboard"]:
            print("clipboard:", shot["clipboard"])
        if shot["images"]:
            print("images:", [(i["kind"], i.get("at"), i["params"], (i.get("image") or ("",))[:3]) for i in shot["images"]])
        if shot.get("send"):
            print("send:", shot["send"])
    print("exit:", run.exit_code)
    if run.stdout or run.stderr:
        print("stdout:", run.stdout)
        print("stderr:", run.stderr)
    for name, text in run.files.items():
        print(f"file {name}:\n{text}")


def build(options):
    if options.no_build:
        return
    if options.rust_bin == DEFAULT_RUST:
        out = subprocess.run(["cargo", "build", "--release"], cwd=RUST_DIR, capture_output=True, text=True)
        if out.returncode != 0:
            sys.exit(f"cargo build failed:\n{out.stderr[-3000:]}")
    if options.go_bin == DEFAULT_GO:
        out = subprocess.run(["go", "build", "-o", "ribbon-go", "."], cwd=GO_DIR, capture_output=True, text=True)
        if out.returncode != 0:
            print(f"go build failed (the Go side will fail every scenario):\n{out.stderr[-3000:]}", file=sys.stderr)


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--list", action="store_true")
    parser.add_argument("--only", action="append", default=[])
    parser.add_argument("--show")
    parser.add_argument("--syntax-lenient", action="store_true")
    parser.add_argument("--style-lenient", action="store_true")
    parser.add_argument("--rust-bin", default=DEFAULT_RUST)
    parser.add_argument("--go-bin", default=DEFAULT_GO)
    parser.add_argument("--no-build", action="store_true")
    parser.add_argument("--jobs", type=int, default=min(4, os.cpu_count() or 1))
    parser.add_argument("--keep", action="store_true", help="keep the work folders")
    parser.add_argument("--verbose", action="store_true")
    parser.add_argument("--ribbons-strict", action="store_true",
                        help="compare ribbon cells and kitty images exactly (tolerance 3), as for a tiny-skia port")
    parser.add_argument("--pixel-tol", type=int, default=None,
                        help="largest channel difference that still matches (default 40, or 3 with --ribbons-strict)")
    parser.add_argument("--pixel-frac", type=float, default=0.002, help="share of pixels allowed past the tolerance")
    parser.add_argument("--work", help="work folder (default: a new folder under /tmp)")
    parser.add_argument("--json-out")
    options = parser.parse_args()

    all_scenarios = scenario_data.SCENARIOS
    names = [s["name"] for s in all_scenarios]
    if len(set(names)) != len(names):
        sys.exit("duplicate scenario names")
    for s in all_scenarios:
        if s["area"] not in AREAS:
            sys.exit(f"scenario {s['name']}: unknown area {s['area']}")
    if options.list:
        for s in all_scenarios:
            print(f"{s['name']:32s} {s['area']:22s} {s.get('kind', 'tui'):4s} {s.get('about', '')}")
        return 0
    selected = all_scenarios
    if options.only:
        patterns = [p for item in options.only for p in item.split(",") if p]
        selected = [s for s in all_scenarios if any(fnmatch.fnmatchcase(s["name"], p) for p in patterns)]
        if not selected:
            sys.exit(f"no scenario matches {patterns}")
    options.rust_bin = os.path.abspath(os.path.expanduser(options.rust_bin))
    options.go_bin = os.path.abspath(os.path.expanduser(options.go_bin))
    build(options)
    # A short base path: paths show on screen and in socket names, the same for both binaries.
    options.base = options.work or tempfile.mkdtemp(prefix="rbp", dir="/tmp")
    os.makedirs(options.base, exist_ok=True)
    os.environ["PARITY_GIT_PATH"] = os.path.dirname(shutil.which("git"))
    fixtures.build_all(os.path.join(options.base, "fixtures"))
    write_tools(options.base)

    if options.show:
        match = [s for s in all_scenarios if s["name"] == options.show]
        if not match:
            sys.exit(f"no scenario {options.show}")
        try:
            show(match[0], options)
        finally:
            if not options.keep:
                shutil.rmtree(options.base, ignore_errors=True)
        return 0

    for path in (options.rust_bin, options.go_bin):
        if not os.path.exists(path):
            print(f"warning: {path} does not exist", file=sys.stderr)

    results = []
    started = time.time()
    jobs = [(s, options) for s in selected]
    if options.jobs > 1 and len(jobs) > 1:
        context = multiprocessing.get_context("spawn")
        with concurrent.futures.ProcessPoolExecutor(options.jobs, mp_context=context) as pool:
            for result in pool.map(evaluate, jobs):
                report(result, options)
                results.append(result)
    else:
        for job in jobs:
            result = evaluate(job)
            report(result, options)
            results.append(result)

    known = [r for r in results if r["problems"] and r["known"]]
    failed = [r for r in results if r["problems"] and not r["known"]]
    for r in failed:
        # Only foreground or italic differences on screen: most likely the syntax colors.
        if all(p.get("only_fg_italic") for p in r["problems"]):
            r["area"] = "syntax"
    summary = {
        "ok": not failed,
        "scenarios": len(results),
        "passed": len(results) - len(failed) - len(known),
        "known": [{"name": r["name"], "why": r["known"], "first_difference": r["problems"][0]["what"]} for r in known],
        "failed": [{"name": r["name"], "area": r["area"], "first_difference": r["problems"][0]["what"],
                    "rust_row": r["problems"][0].get("rust_row"), "go_row": r["problems"][0].get("go_row"),
                    "only_fg_italic": r["problems"][0].get("only_fg_italic", False),
                    "differences": len(r["problems"])} for r in failed],
        "style_tolerated": {r["name"]: r["style"][0] for r in results if r.get("style")},
        "rust_bin": options.rust_bin,
        "go_bin": options.go_bin,
        "seconds": round(time.time() - started, 1),
    }
    if options.syntax_lenient:
        cells = sum(r["syntax_cells"] for r in results)
        mismatches = sum(r["syntax_mismatches"] for r in results)
        summary["syntax"] = {
            "cells": cells,
            "mismatched": mismatches,
            "mismatch_percent": round(100.0 * mismatches / cells, 2) if cells else 0.0,
            "by_scenario": {r["name"]: round(100.0 * r["syntax_mismatches"] / r["syntax_cells"], 2)
                            for r in results if r["syntax_cells"]},
        }
    if options.keep:
        summary["work"] = options.base
    else:
        shutil.rmtree(options.base, ignore_errors=True)
    print(f"\n{summary['passed']}/{summary['scenarios']} scenarios match" + (f", {len(known)} differ as known" if known else ""))
    print("=== summary (JSON) ===")
    text = json.dumps(summary, indent=2, ensure_ascii=False)
    print(text)
    if options.json_out:
        with open(options.json_out, "w") as f:
            f.write(text + "\n")
    return 0 if not failed else 1


def report(result, options):
    if not result["problems"]:
        note = f"   (steps with no visible change: {result['noop_steps']})" if options.verbose and result.get("noop_steps") else ""
        print(f"PASS {result['name']}{note}", flush=True)
        return
    if result["known"]:
        print(f"KNOWN {result['name']}: {result['known']}", flush=True)
        print(f"    {result['problems'][0]['what']}")
        return
    print(f"FAIL {result['name']} [{result['area']}]", flush=True)
    shown = result["problems"] if options.verbose else result["problems"][:4]
    for problem in shown:
        print(f"    {problem['what']}")
        if "rust_row" in problem:
            print(f"      rust row {problem['row']:2d}: |{problem['rust_row']}|")
            print(f"      go   row {problem['row']:2d}: |{problem['go_row']}|")
        if "trace" in problem and options.verbose:
            print(problem["trace"])
    if len(result["problems"]) > len(shown):
        print(f"    ... {len(result['problems']) - len(shown)} more differences (--verbose shows all)")


if __name__ == "__main__":
    sys.exit(main())
