#!/usr/bin/env python3
import fcntl
import json
import os
import pty
import select
import shutil
import signal
import struct
import sys
import tempfile
import termios
import time
from collections import Counter
from datetime import datetime, timedelta, timezone

import pyte
from fontTools.ttLib import TTFont
from PIL import Image, ImageDraw, ImageFont

ROOT = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", ".."))
GYM = os.path.join(ROOT, "bin", "gym")
OUT = os.path.join(ROOT, "docs", "demo.gif")
COLS, ROWS = 100, 30
DAY = datetime(2026, 12, 21, 9, 0, tzinfo=timezone.utc)

FAKE_CLAUDE = r'''#!/usr/bin/env python3
import json, re, sys, time
if "--help" in sys.argv:
    print("Usage: claude -p --output-format json --max-turns --no-session-persistence")
    sys.exit(0)
p = sys.stdin.read()
time.sleep(0.7)


def feat(by, q="none", checked=False):
    return {"introduced_by": by, "decided_by": by, "failure_response": "delegated" if by == "agent" else "user_hypothesis", "questions": q,
            "corrections": "none", "verified_output": checked, "engagement": "flat"}


TOPICS = {
    "client hello": ("reading the ClientHello before the TLS library consumes it", feat("user", "conceptual"), 0),
    "ja4": ("computing a JA4 fingerprint from cipher and extension lists", feat("agent"), 1),
    "user-agent": ("judging a TLS fingerprint against the claimed browser", feat("user", "none", True), 0),
    "counter": ("counting requests of one client across several nodes", feat("user", "none", True), 0),
    "redis is down": ("choosing what a limiter does when its store fails", feat("agent"), 2),
    "unit": ("ordering systemd units by readiness", feat("agent"), 3),
    "logrotate": ("rotating a log that a process keeps open", feat("agent"), 1),
}
if "<<gym:chapter" in p:
    eps = []
    for word, (concept, f, absorbed) in TOPICS.items():
        refs = [int(n) for n, t in re.findall(r"(?m)^#(\d+) USER: (.*)$", p) if word in t.lower()]
        if refs:
            eps.append(dict(concept=concept, summary="Worked on it in this chunk.", kind="mechanism", durability="high", blast_radius="high",
                            delegation="passive" if f["decided_by"] == "agent" else "none", features=f, absorbed_failures=absorbed, stuck=False,
                            refs=refs, quotes=[]))
    out = json.dumps({"episodes": eps})
elif "<<gym:merge" in p:
    def ids(word):
        return [m.group(1) for m in re.finditer(r"(?m)^(c\d{3}-e\d+) \|(.*)$", p) if TOPICS[word][0] in m.group(2)]
    def skill(key, title, sentence, word, domain):
        return dict(key=key, title=title, sentence=sentence, domain=domain, shape="whole", stuck_points=[], episodes=ids(word), focus=False)
    out = json.dumps({"skills": [
        skill("read-client-hello", "Read the ClientHello in time", "Capture the ClientHello before the TLS library consumes it.", "client hello", "network security"),
        skill("compute-ja4", "Compute JA4 from the hello", "Compute a JA4 fingerprint from raw ClientHello bytes.", "ja4", "network security"),
        skill("judge-user-agent", "Judge a User-Agent claim", "Decide whether a fingerprint fits the claimed browser.", "user-agent", "network security"),
        skill("shared-counters", "Count requests across nodes", "Build a request counter that all nodes share.", "counter", "backend"),
        skill("limiter-store-failure", "Limiter with a failed store", "Decide what a limiter does when its store is down.", "redis is down", "backend"),
        skill("systemd-readiness", "Order systemd units by readiness", "Start a service only when its dependency can answer.", "unit", "linux"),
        skill("logrotate-open-files", "Rotate a log that stays open", "Rotate a log file without losing lines.", "logrotate", "linux")],
        "areas": [
            dict(key="tls-client-identity", title="Identify clients from the TLS handshake", domain="network security", focus=False,
                 sentence="Fingerprint a TLS client from its first bytes and test it against its User-Agent.",
                 skills=["read-client-hello", "compute-ja4", "judge-user-agent"]),
            dict(key="distributed-rate-limits", title="Limit requests across nodes", domain="backend", focus=False,
                 sentence="Limit one client across several nodes, also when the shared store fails.",
                 skills=["shared-counters", "limiter-store-failure"])],
        "dropped": [], "focus_missing": []})
else:
    out = open(SAMPLE).read()
print(json.dumps({"type": "result", "subtype": "success", "is_error": False, "result": out}))
'''


def stamp(day, minute):
    return (DAY - timedelta(days=day) + timedelta(minutes=minute)).strftime("%Y-%m-%dT%H:%M:%S.000Z")


def tool_run(n):
    rows = ["%d\tt13d1516h2_8daaf6152771_%012x\t0000,0017,ff01,000a,000b,0023,0010,0005,000d,0012,0033,002d,002b,001b" % (50000 + i, i * 7919)
            for i in range(n)]
    return "\n".join(rows)


GO_CODE = "\n".join("func (c *helloConn) step%d(b []byte) (int, error) {\n\tif c.done {\n\t\treturn c.Conn.Read(b)\n\t}\n"
                     "\tn, err := c.Conn.Read(b)\n\tc.buf = append(c.buf, b[:n]...)\n\treturn n, err\n}" % i for i in range(60))


ANSWER = ("The login service terminates TLS itself, so the first bytes reach this process before the library parses them. I changed the "
          "listener, ran the tests and compared the values with a packet capture for the same source port. They match. The change keeps "
          "every byte in order, so the handshake still works, and the access log now has the value on each request line. ")
PHASES = [(12, 4, "where can we still read the client hello?"), (17, 5, "compute the ja4 value from it"),
          (10, 4, "is this really chrome? check it against its user-agent"), (14, 5, "the counter must be shared by all three nodes"),
          (6, 3, "and when redis is down? just pick something"), (3, 4, "the unit starts before redis answers, fix it"),
          (8, 4, "back to ja4: chromium gives a new value each time"), (2, 3, "logrotate loses lines, fix it"),
          (4, 4, "test the counter with two nodes")]


def long_session():
    turns, minutes, at = [], [], 0
    for count, pace, text in PHASES:
        for i in range(count):
            turns += [text, ANSWER * 2]
            minutes += [at, at + pace - 1]
            at += pace
    return turns, minutes


def claude_code(home, day, turns, tools=0, minutes=None):
    sid = "00000000-0000-4000-8000-%012d" % day
    d = os.path.join(home, ".claude", "projects", "-home-dev-ticketing")
    os.makedirs(d, exist_ok=True)
    path = os.path.join(d, sid + ".jsonl")
    with open(path, "w") as f:
        for i, text in enumerate(turns):
            at = stamp(day, minutes[i] if minutes else i)
            if i % 2 == 0:
                e = {"type": "user", "uuid": "u%d" % i, "sessionId": sid, "timestamp": at, "cwd": "/home/dev/ticketing",
                     "message": {"role": "user", "content": text}}
            else:
                e = {"type": "assistant", "uuid": "a%d" % i, "sessionId": sid, "timestamp": at,
                     "message": {"role": "assistant", "content": [{"type": "text", "text": text}]}}
            f.write(json.dumps(e) + "\n")
        for t in range(tools):
            f.write(json.dumps({"type": "assistant", "uuid": "t%d" % t, "sessionId": sid, "timestamp": stamp(day, 50 + t),
                                "message": {"role": "assistant", "content": [
                                    {"type": "tool_use", "id": "x%d" % t, "name": "Edit", "input": {"file_path": "hello.go", "new_string": GO_CODE}}]}}) + "\n")
            f.write(json.dumps({"type": "user", "uuid": "r%d" % t, "sessionId": sid, "timestamp": stamp(day, 51 + t), "cwd": "/home/dev/ticketing",
                                "message": {"role": "user", "content": [{"type": "tool_result", "tool_use_id": "x%d" % t, "content": tool_run(40)}]}}) + "\n")
    when = (DAY - timedelta(days=day)).timestamp()
    os.utime(path, (when, when))


def codex(home, day, turns):
    ts = DAY - timedelta(days=day)
    d = os.path.join(home, ".codex", "sessions", ts.strftime("%Y/%m/%d"))
    os.makedirs(d, exist_ok=True)
    uid = "7f9a1c2e-1111-4bbb-8ccc-%012d" % day
    path = os.path.join(d, "rollout-%s-%s.jsonl" % (ts.strftime("%Y-%m-%dT%H-%M-%S"), uid))
    with open(path, "w") as f:
        f.write(json.dumps({"timestamp": stamp(day, 0), "type": "session_meta", "payload": {"id": uid, "cwd": "/home/dev/api"}}) + "\n")
        for i, text in enumerate(turns):
            role, kind = ("user", "input_text") if i % 2 == 0 else ("assistant", "output_text")
            f.write(json.dumps({"timestamp": stamp(day, i + 1), "type": "response_item",
                                "payload": {"type": "message", "role": role, "content": [{"type": kind, "text": text}]}}) + "\n")
        f.write(json.dumps({"timestamp": stamp(day, 9), "type": "response_item",
                            "payload": {"type": "message", "role": "assistant", "content": [{"type": "output_text", "text": GO_CODE}]}}) + "\n")
    os.utime(path, (ts.timestamp(), ts.timestamp()))


def claude_app(home, chats):
    convs = []
    for n, (day, name, turns) in enumerate(chats):
        msgs, parent = [], "00000000-0000-4000-8000-000000000000"
        for i, text in enumerate(turns):
            uid = "m%d-%d" % (n, i)
            msgs.append({"uuid": uid, "parent_message_uuid": parent, "sender": "human" if i % 2 == 0 else "assistant",
                         "created_at": stamp(day, i), "updated_at": stamp(day, i), "text": "",
                         "content": [{"type": "text", "text": text}], "attachments": [], "files": []})
            parent = uid
        convs.append({"uuid": "c%d" % n, "name": name, "created_at": stamp(day, 0), "updated_at": stamp(day, len(turns)),
                      "account": {"uuid": "a"}, "chat_messages": msgs})
    d = os.path.join(home, "gym", "exports", "data-2026-12-20")
    os.makedirs(d, exist_ok=True)
    json.dump(convs, open(os.path.join(d, "conversations.json"), "w"))


def build_home():
    home = tempfile.mkdtemp(prefix="gym-demo-")
    claude_code(home, 1, ["postgres replica lag spikes every night",
                          "The nightly VACUUM on the primary writes a large WAL burst. The replica applies it in one process, so lag grows."], tools=1)
    turns, minutes = long_session()
    turns[0] = "add bot detection to the login service. " + turns[0]
    claude_code(home, 2, turns, minutes=minutes)
    codex(home, 3, ["per-key rate limit across three api nodes",
                    "Each node counts alone, so a key gets three times the limit. I moved the counter to Redis with a sliding window."])
    claude_app(home, [(5, "Lease termination letter", ["write the termination letter for my flat", "Here is a letter that gives notice under the statutory period."]),
                      (10, "Growth rate formula for quarterly sales", ["how do I compute quarter over quarter growth", "Use =(B3-B2)/B2 and format the column as a percentage."])])
    claude_code(home, 7, ["move terraform state to an s3 backend",
                          "I added a backend block with S3 and a DynamoDB lock table, then ran terraform init -migrate-state."], tools=2)
    bindir = os.path.join(home, "bin")
    os.makedirs(bindir)
    with open(os.path.join(bindir, "claude"), "w") as f:
        f.write(FAKE_CLAUDE.replace("SAMPLE", repr(os.path.join(ROOT, "testdata", "gym-sample.md"))))
    os.chmod(os.path.join(bindir, "claude"), 0o755)
    json.dump({"agent": "claude", "since": "30d", "chunk_bytes": 14000}, open(os.path.join(home, "gym", "config.json"), "w"))
    env = dict(PATH=bindir + ":/usr/bin:/bin", HOME=home, GYM_HOME=os.path.join(home, "gym"),
               CLAUDE_CONFIG_DIR=os.path.join(home, ".claude"), CODEX_HOME=os.path.join(home, ".codex"),
               GYM_OPENCODE_DB=os.path.join(home, "none.db"), GYM_CLIPBOARD_FILE=os.path.join(home, "clip"),
               TERM="xterm-256color", COLORTERM="truecolor", LANG="C.UTF-8")
    return home, env


pyte.graphics.TEXT[2] = "+strikethrough"


class Recorder:
    def __init__(self):
        self.screen = pyte.Screen(COLS, ROWS)
        self.stream = pyte.ByteStream(self.screen)
        self.frames = []
        self.fd = None

    def shot(self, ms):
        grid = [[(c.data, c.fg, c.bg, c.bold, c.italics, c.reverse, c.strikethrough)
                 for c in (self.screen.buffer[y][x] for x in range(COLS))] for y in range(ROWS)]
        if self.frames and self.frames[-1][0] == grid:
            self.frames[-1][1] += ms
        else:
            self.frames.append([grid, ms])

    def pump(self, seconds):
        end = time.time() + seconds
        while time.time() < end:
            r, _, _ = select.select([self.fd], [], [], 0.03)
            if not r:
                continue
            try:
                data = os.read(self.fd, 65536)
            except OSError:
                return
            if b"\x1b]11;?" in data:
                os.write(self.fd, b"\x1b]11;rgb:1e1e/1e1e/2e2e\x1b\\")
            if b"\x1b[6n" in data:
                os.write(self.fd, b"\x1b[1;1R")
            self.stream.feed(data)

    def key(self, k, wait=0.35, ms=600):
        os.write(self.fd, k.encode())
        self.pump(wait)
        self.shot(ms)

    def until(self, text, timeout=20, every=0.3, ms=140):
        end = time.time() + timeout
        while time.time() < end:
            self.pump(every)
            self.shot(ms)
            if text in "\n".join(self.screen.display):
                return
        sys.exit("demo: %r did not appear" % text)


def record(env, home):
    rec = Recorder()
    prompt = "\x1b[38;2;137;180;250m~/work\x1b[0m \x1b[38;2;166;227;161m$\x1b[0m "
    rec.stream.feed(prompt.encode())
    rec.shot(700)
    for ch in "gym":
        rec.stream.feed(ch.encode())
        rec.shot(110)
    rec.shot(350)
    pid, rec.fd = pty.fork()
    if pid == 0:
        os.chdir(home)
        os.execve(GYM, ["gym"], env)
    fcntl.ioctl(rec.fd, termios.TIOCSWINSZ, struct.pack("HHHH", ROWS, COLS, 0, 0))
    os.kill(pid, signal.SIGWINCH)
    rec.screen.reset()
    rec.until("sessions", ms=100)
    rec.shot(2400)
    rec.key("\x1b[B", ms=900)
    rec.key("\r", wait=0.8, ms=3000)
    rec.key("\r", wait=0.2, ms=150)
    rec.until("MAIN AREAS")
    rec.shot(5000)
    for _ in range(4):
        rec.key("\x1b[B", ms=700)
    rec.shot(1200)
    rec.key("\r", wait=0.2, ms=150)
    rec.until("labs written")
    rec.shot(2000)
    for _ in range(2):
        rec.key("\x1b[A", ms=300)
    rec.key("\r", wait=1.2, ms=2600)
    for _ in range(16):
        rec.key("\x1b[B", wait=0.08, ms=110)
    rec.shot(2200)
    for _ in range(5):
        rec.key("\t", wait=0.15, ms=260)
    rec.key("\r", wait=0.6, ms=900)
    for _ in range(8):
        rec.key("\x1b[B", wait=0.08, ms=120)
    rec.shot(4000)
    os.kill(pid, signal.SIGTERM)
    return rec.frames


BG, FG = (30, 30, 46), (205, 214, 244)
NAMED = {"black": (69, 71, 90), "red": (243, 139, 168), "green": (166, 227, 161), "brown": (249, 226, 175),
         "yellow": (249, 226, 175), "blue": (137, 180, 250), "magenta": (245, 194, 231), "cyan": (148, 226, 213),
         "white": (186, 194, 222), "brightblack": (88, 91, 112), "brightred": (243, 139, 168),
         "brightgreen": (166, 227, 161), "brightyellow": (249, 226, 175), "brightblue": (137, 180, 250),
         "brightmagenta": (245, 194, 231), "brightcyan": (148, 226, 213), "brightwhite": (230, 233, 245)}


def color(c, default):
    if c in (None, "default"):
        return default
    if c in NAMED:
        return NAMED[c]
    try:
        return tuple(int(c[i:i + 2], 16) for i in (0, 2, 4))
    except ValueError:
        return default


FONT_DIR = "/usr/share/fonts/truetype/dejavu/"
SIZE, CW, CH, PAD, BAR = 15, 9, 19, 16, 34


def fonts():
    chain = [FONT_DIR + "DejaVuSansMono.ttf", FONT_DIR + "DejaVuSans.ttf", "/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc"]
    faces = {}
    for style, f in {"": "DejaVuSansMono.ttf", "b": "DejaVuSansMono-Bold.ttf", "i": "DejaVuSansMono-Oblique.ttf",
                     "bi": "DejaVuSansMono-BoldOblique.ttf"}.items():
        faces[style] = ImageFont.truetype(FONT_DIR + f, SIZE)
    fallback = []
    for path in chain:
        tt = TTFont(path, fontNumber=0) if path.endswith(".ttc") else TTFont(path)
        fallback.append((set(tt.getBestCmap()), ImageFont.truetype(path, SIZE)))
    return faces, fallback


def render(grid, faces, fallback):
    w, h = COLS * CW + 2 * PAD, ROWS * CH + 2 * PAD + BAR
    im = Image.new("RGB", (w, h), (17, 17, 27))
    d = ImageDraw.Draw(im)
    d.rounded_rectangle([0, 0, w - 1, h - 1], radius=12, fill=BG)
    for i, c in enumerate([(243, 139, 168), (249, 226, 175), (166, 227, 161)]):
        d.ellipse([18 + i * 22, 12, 30 + i * 22, 24], fill=c)
    for y, row in enumerate(grid):
        for x, (ch, fg, bg, bold, ital, rev, faint) in enumerate(row):
            f, b = color(fg, FG), color(bg, BG)
            if rev:
                f, b = b, f
            if faint:
                f = tuple((a + 2 * c) // 3 for a, c in zip(f, b))
            px, py = PAD + x * CW, BAR + PAD + y * CH
            if b != BG:
                d.rectangle([px, py, px + CW - 1, py + CH - 1], fill=b)
            if ch.strip():
                face = faces[("b" if bold else "") + ("i" if ital else "")]
                if ord(ch[0]) not in fallback[0][0]:
                    face = next((fnt for cmap, fnt in fallback[1:] if ord(ch[0]) in cmap), face)
                d.text((px, py + 1), ch, font=face, fill=f)
    return im


def main():
    if not os.path.exists(GYM):
        sys.exit("demo: build bin/gym first (make build)")
    home, env = build_home()
    try:
        frames = record(env, home)
    finally:
        shutil.rmtree(home, ignore_errors=True)
    faces, fallback = fonts()
    images = [render(g, faces, fallback) for g, _ in frames]
    flat = Counter()
    for im in images:
        for n, c in im.getcolors(1 << 24):
            flat[c] += n
    flat = [c for c, _ in flat.most_common(255)]
    palette = Image.new("P", (1, 1))
    palette.putpalette([v for c in flat + [BG] * (256 - len(flat)) for v in c])
    out = [im.quantize(palette=palette, dither=Image.Dither.NONE) for im in images]
    os.makedirs(os.path.dirname(OUT), exist_ok=True)
    out[0].save(OUT, save_all=True, append_images=out[1:], duration=[ms for _, ms in frames], loop=0, optimize=True)
    print("demo: %s, %d frames, %.1f s, %d KB" % (OUT, len(frames), sum(ms for _, ms in frames) / 1000, os.path.getsize(OUT) // 1024))


if __name__ == "__main__":
    main()
