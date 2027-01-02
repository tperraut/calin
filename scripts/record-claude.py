#!/usr/bin/env python3
"""Record a Claude Code stream-json conversation, both directions, for a fixture.

The CLI is driven the way the Claude runner drives it: one long-lived process,
user turns and permission answers on stdin, everything it prints on stdout.

Usage:
    scripts/record-claude.py SCENARIO.json --out fixtures/raw/claude-<version>/<name>.jsonl
        [--workdir DIR] [--scrub fixtures/claude/<version>/<name>.jsonl]

The recording is RAW: it holds local paths and account details. It belongs in
the git-ignored fixtures/raw/. Pass --scrub to also run scripts/scrub-fixture.py
on it, then read the scrubbed file before committing it.

A scenario is a JSON object. Only `turns` is required, unless `usage` is set.

    {
      "files": {"notes.txt": "one\n"},     files created in the working directory first
      "dirs": {"other": {"a.txt": "a\n"}},  directories created NEXT TO the working directory, as
                                            <workdir>-<label>, with their files; `{other}` in a
                                            turn is replaced by that directory's path (the
                                            scrubber then turns it into /work-other)
      "turns": ["first prompt", "..."],     one user message each; the next is sent after `result`
      "model": "haiku",                     default "haiku"
      "permission_mode": "default",         default "default"
      "args": ["--tools", "Read,Write"],    extra CLI arguments
      "env": {"NAME": "value"},             extra environment variables for the CLI
      "permissions": ["deny", "allow"],     answers to permission requests, in order; the last
                                            one repeats; default ["allow"]
      "deny_message": "Not allowed.",       sent with a deny
      "grant": true,                        an allow also carries `updatedPermissions`: the
                                            request's `addDirectories` and `addRules` suggestions,
                                            so the CLI stops asking about that directory
      "interrupt": {                        send an interrupt request ...
        "turn": 1,                          ... during this turn (1-based) ...
        "after_tool_use": "Bash",           ... once the CLI reported a call of this tool ...
        "delay": 4.0                        ... and this many seconds passed
      },
      "mid_turn": {                         write one more user message during a turn ...
        "turn": 1,                          ... during this turn (1-based) ...
        "after_tool_use": "Bash",           ... at the first call of this tool ...
        "at": "tool_use",                   ... as soon as the call is reported ("tool_use") or
                                            once its result is ("tool_result") ...
        "text": "Also say hello."           ... with this text, or one message per text of a list
      },
      "ids": true,                          give each user message a `uuid`, as the runner does
      "results": 2,                         how many `result`s end the recording, when the CLI starts
                                            turns by itself; default the number of `turns`
      "resume_from": "edit-existing-file",  continue the conversation of that scenario's raw
                                            recording (same --out directory), in its directory
      "context_usage": {                    ask for the context usage (`get_context_usage`) ...
        "at_start": true,                   ... before the first turn ...
        "during_tool_use": "Bash",          ... right after the CLI reported a call of this tool ...
        "after_result": true                ... and after each turn's `result`
      },
      "usage": true,                        send only a `get_usage` request (the plan's limits, no model
                                            call) and record its answer; `turns` is not needed
      "persist": true,                     keep the conversation on disk so it can be resumed
      "timeout": 180                        give up after this many seconds, default 180
    }

Without --workdir the CLI runs in a new temporary directory. Never record inside
a repository: the transcript would describe it.
"""

import argparse
import json
import os
import subprocess
import sys
import tempfile
import threading
import time
import uuid


def load_previous(out_path: str, name: str) -> tuple[str, str]:
    """The working directory and conversation id of an earlier raw recording."""
    path = os.path.join(os.path.dirname(os.path.abspath(out_path)), name + ".jsonl")
    workdir = session = None
    with open(path, encoding="utf-8") as f:
        for line in f:
            record = json.loads(line)
            if record.get("dir") == "meta" and "workdir" in record:
                workdir = record["workdir"]
            msg = record.get("msg") or {}
            if record.get("dir") == "out" and msg.get("type") == "system" and msg.get("subtype") == "init":
                session = msg.get("session_id")
    if not workdir or not session:
        sys.exit(f"error: {path} names no working directory or conversation id")
    return workdir, session


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    ap.add_argument("scenario")
    ap.add_argument("--out", required=True, help="raw recording to write (under fixtures/raw/)")
    ap.add_argument("--workdir", help="directory to run the CLI in (default: a new temporary one)")
    ap.add_argument("--scrub", help="also write the scrubbed fixture here")
    ap.add_argument("--claude", default=os.environ.get("CALIN_CLAUDE_BIN", "claude"))
    args = ap.parse_args()

    with open(args.scenario, encoding="utf-8") as f:
        scenario = json.load(f)
    turns = scenario.get("turns", [])
    answers = scenario.get("permissions") or ["allow"]
    interrupt = scenario.get("interrupt")
    mid_turn = scenario.get("mid_turn")
    timeout = scenario.get("timeout", 180)

    resume = None
    if scenario.get("resume_from"):
        workdir, resume = load_previous(args.out, scenario["resume_from"])
    else:
        workdir = args.workdir or tempfile.mkdtemp(prefix="calin-record-")
    workdir = os.path.realpath(workdir)
    os.makedirs(workdir, exist_ok=True)
    for name, content in scenario.get("files", {}).items():
        path = os.path.join(workdir, name)
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "w", encoding="utf-8") as f:
            f.write(content)

    for label, files in scenario.get("dirs", {}).items():
        side = f"{workdir}-{label}"
        os.makedirs(side, exist_ok=True)
        for name, content in files.items():
            path = os.path.join(side, name)
            os.makedirs(os.path.dirname(path), exist_ok=True)
            with open(path, "w", encoding="utf-8") as f:
                f.write(content)
        turns = [turn.replace("{" + label + "}", side) for turn in turns]

    cmd = [
        args.claude, "-p",
        "--input-format", "stream-json",
        "--output-format", "stream-json",
        "--verbose",
        "--include-partial-messages",
        "--permission-prompt-tool", "stdio",
        "--permission-mode", scenario.get("permission_mode", "default"),
        "--model", scenario.get("model", "haiku"),
    ]  # fmt: skip
    if not scenario.get("persist") and not resume:
        cmd.append("--no-session-persistence")
    if resume:
        cmd += ["--resume", resume]
    cmd += scenario.get("args", [])

    os.makedirs(os.path.dirname(os.path.abspath(args.out)), exist_ok=True)
    rec = open(args.out, "w", encoding="utf-8")
    lock = threading.Lock()

    def record(obj: dict) -> None:
        with lock:
            rec.write(json.dumps(obj, ensure_ascii=False) + "\n")
            rec.flush()

    record({"dir": "meta", "workdir": workdir, "cmd": cmd[1:], "scenario": scenario})
    proc = subprocess.Popen(
        cmd, cwd=workdir, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
        text=True, bufsize=1, start_new_session=True, env={**os.environ, **scenario.get("env", {})},
    )  # fmt: skip

    def send(obj: dict) -> None:
        record({"dir": "in", "msg": obj})
        try:
            proc.stdin.write(json.dumps(obj) + "\n")
            proc.stdin.flush()
        except (BrokenPipeError, ValueError):
            pass

    def user(text: str) -> None:
        message = {"type": "user", "message": {"role": "user", "content": [{"type": "text", "text": text}]}}
        if scenario.get("ids"):
            message["uuid"] = str(uuid.uuid4())
        send(message)

    def user_mid_turn() -> None:
        texts = mid_turn["text"]
        for text in [texts] if isinstance(texts, str) else texts:
            user(text)

    def give_up() -> None:
        time.sleep(timeout)
        print(f"error: no end after {timeout}s, killing the CLI", file=sys.stderr)
        try:
            os.killpg(proc.pid, 9)
        except ProcessLookupError:
            pass

    threading.Thread(target=give_up, daemon=True).start()

    turn = 1
    results = 0
    asked = 0
    interrupted = False
    # The id of the call the mid-turn message waits on, then True once it is written.
    mid_turn_call = None
    contexts = 0
    # The last turn's answer to a context request is still to come.
    last_context = None
    probe = scenario.get("context_usage") or {}

    def ask_context() -> str:
        nonlocal contexts
        contexts += 1
        request_id = f"calin-context-{contexts}"
        send({"type": "control_request", "request_id": request_id, "request": {"subtype": "get_context_usage"}})
        return request_id

    if scenario.get("usage"):
        # No turn and no model call: the answer to `get_usage` is the whole recording.
        last_context = "calin-usage"
        send({"type": "control_request", "request_id": last_context, "request": {"subtype": "get_usage"}})
    else:
        if probe.get("at_start"):
            ask_context()
        user(turns[0])
    for line in proc.stdout:
        line = line.strip()
        if not line:
            continue
        try:
            msg = json.loads(line)
        except ValueError:
            record({"dir": "out_raw", "line": line})
            continue
        record({"dir": "out", "msg": msg})
        kind = msg.get("type")

        if kind == "control_request" and msg.get("request", {}).get("subtype") == "can_use_tool":
            request = msg["request"]
            answer = answers[min(asked, len(answers) - 1)]
            asked += 1
            if answer == "allow":
                response = {"behavior": "allow", "updatedInput": request.get("input", {})}
                grants = [
                    suggestion
                    for suggestion in request.get("permission_suggestions") or []
                    if suggestion.get("type") in ("addDirectories", "addRules")
                ]
                if scenario.get("grant") and grants:
                    response["updatedPermissions"] = grants
            else:
                response = {"behavior": "deny", "message": scenario.get("deny_message", "Denied by the user.")}
            send({
                "type": "control_response",
                "response": {"subtype": "success", "request_id": msg["request_id"], "response": response},
            })  # fmt: skip

        if (
            kind == "assistant"
            and interrupt
            and not interrupted
            and turn == interrupt.get("turn", 1)
            and any(
                block.get("type") == "tool_use" and block.get("name") == interrupt.get("after_tool_use")
                for block in msg.get("message", {}).get("content", [])
            )
        ):
            interrupted = True

            def later() -> None:
                time.sleep(interrupt.get("delay", 4.0))
                send({"type": "control_request", "request_id": "interrupt-1", "request": {"subtype": "interrupt"}})

            threading.Thread(target=later, daemon=True).start()

        if mid_turn and mid_turn_call is None and kind == "assistant" and turn == mid_turn.get("turn", 1):
            call = next(
                (
                    block
                    for block in msg.get("message", {}).get("content", [])
                    if block.get("type") == "tool_use" and block.get("name") == mid_turn.get("after_tool_use")
                ),
                None,
            )
            if call is not None:
                mid_turn_call = call.get("id")
                if mid_turn.get("at", "tool_use") == "tool_use":
                    mid_turn_call = True
                    user_mid_turn()
        elif mid_turn and isinstance(mid_turn_call, str) and kind == "user":
            answered = [
                block
                for block in (msg.get("message", {}).get("content") or [])
                if isinstance(block, dict) and block.get("tool_use_id") == mid_turn_call
            ]
            if answered:
                mid_turn_call = True
                user_mid_turn()

        if (
            kind == "assistant"
            and probe.get("during_tool_use")
            and any(
                block.get("type") == "tool_use" and block.get("name") == probe["during_tool_use"]
                for block in msg.get("message", {}).get("content", [])
            )
        ):
            ask_context()

        if kind == "control_response" and msg.get("response", {}).get("request_id") == last_context:
            break

        if kind == "result":
            results += 1
            if probe.get("after_result"):
                request_id = ask_context()
            if turn < len(turns):
                turn += 1
                user(turns[turn - 1])
            elif results < scenario.get("results", len(turns)):
                continue
            elif probe.get("after_result"):
                last_context = request_id
            else:
                break

    try:
        proc.stdin.close()
    except BrokenPipeError:
        pass
    try:
        proc.wait(timeout=20)
    except subprocess.TimeoutExpired:
        os.killpg(proc.pid, 9)
        proc.wait()
    stderr = proc.stderr.read()
    record({"dir": "meta", "exit": proc.returncode, "stderr": stderr[-2000:], "turns_done": turn})
    rec.close()
    print(f"recorded {args.out} (exit {proc.returncode}) in {workdir}")
    if stderr.strip():
        print("stderr: " + stderr.strip()[-500:])

    if args.scrub:
        scrubber = os.path.join(os.path.dirname(os.path.abspath(__file__)), "scrub-fixture.py")
        return subprocess.call([sys.executable, scrubber, args.out, args.scrub, "--workdir", workdir])
    return 0


if __name__ == "__main__":
    sys.exit(main())
