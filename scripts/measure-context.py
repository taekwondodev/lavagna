# /// script
# dependencies = ["tiktoken==0.14.0"]
# ///

"""Measure and gate agent-facing token usage for lavagna v2 commands."""

import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import urllib.request

import tiktoken

ROOT = Path(__file__).resolve().parents[1]
ENC = tiktoken.get_encoding("o200k_base")
FIXED_CAP = "7f3a9c12e48b605d91a4c8e27b3f10d6a59e4c82f1b7d3069a4e2c71f8b5d03a"

# Strict token ceilings for v2 agent-facing I/O (command + stdout + stderr).
LIMITS = {
    "help": 160,
    "diff_approve": 90,
    "diff_with_comments": 140,
    "spec_with_quote_and_choice": 130,
    "bench_approve": 95,
}


def count(text: str) -> dict:
    norm = re.sub(r"http://127\.0\.0\.1:\d+/s/[0-9a-f]{64}/", "http://127.0.0.1:12345/s/" + FIXED_CAP + "/", text)
    return {"bytes": len(norm.encode()), "tokens": len(ENC.encode(norm))}


def run_review(binary: Path, cwd: Path, args: list[str], submit_body: dict) -> tuple[str, dict]:
    env = {"PATH": os.environ["PATH"], "HOME": str(cwd), "BROWSER": "true"}
    proc = subprocess.Popen(
        [str(binary), *args],
        cwd=cwd,
        env=env,
        stdin=subprocess.DEVNULL,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
    )
    try:
        status = proc.stderr.readline()
        m = re.search(r"http://127\.0\.0\.1:\d+/s/[0-9a-f]{64}/", status)
        if not m:
            raise RuntimeError("missing URL: " + status + proc.stdout.read())
        url = m.group()
        with urllib.request.urlopen(url + "data", timeout=10) as resp:
            data = json.loads(resp.read())
        origin = url.split("/s/")[0]
        req = urllib.request.Request(
            url + "submit",
            data=json.dumps(submit_body).encode(),
            headers={
                "Origin": origin,
                "Content-Type": "application/json",
                "Lavagna-Token": data["token"],
            },
        )
        with urllib.request.urlopen(req, timeout=10) as reply:
            assert reply.status == 200
        stdout, stderr = proc.communicate(timeout=10)
        if proc.returncode != 0:
            raise RuntimeError(stdout + stderr)
        transcript = "lavagna " + " ".join(args) + "\n" + status + stdout + stderr
        return transcript, json.loads(stdout.strip())
    finally:
        if proc.poll() is None:
            proc.kill()
            proc.wait()


def main():
    with tempfile.TemporaryDirectory(prefix="lavagna-v2-context-", dir="/tmp") as tmp:
        td = Path(tmp)
        binary = td / "lavagna"
        subprocess.run(["go", "build", "-o", str(binary), "."], cwd=ROOT, check=True)

        repo = td / "repo"
        repo.mkdir()
        git_env = {
            **os.environ,
            "GIT_AUTHOR_NAME": "Test",
            "GIT_AUTHOR_EMAIL": "t@example.com",
            "GIT_COMMITTER_NAME": "Test",
            "GIT_COMMITTER_EMAIL": "t@example.com",
        }
        subprocess.run(["git", "init", "-b", "main"], cwd=repo, env=git_env, check=True, stdout=subprocess.DEVNULL)
        (repo / "main.go").write_text("package main\nfunc main() {}\n")
        subprocess.run(["git", "add", "main.go"], cwd=repo, env=git_env, check=True)
        subprocess.run(["git", "commit", "-m", "init"], cwd=repo, env=git_env, check=True, stdout=subprocess.DEVNULL)
        (repo / "main.go").write_text("package main\nfunc main() { println(\"hi\") }\n")
        (repo / "spec.md").write_text("# Spec\n\nKeep it stateless.\n\n## Model {id=\"model\"}\n- [one] One-shot {recommended}\n- [two] Multi-round\n")
        (repo / "eval.json").write_text(json.dumps({
            "title": "Eval",
            "runs": ["base", "new"],
            "baseline": "base",
            "metrics": [{"id": "score", "label": "Score", "better": "higher", "values": [0.8, 0.9]}],
        }))

        help_res = subprocess.run([str(binary), "--help"], capture_output=True, text=True, check=True)
        help_text = "lavagna --help\n" + help_res.stdout + help_res.stderr

        t_approve, r_approve = run_review(binary, repo, ["review"], {"verdict": "approve"})
        assert r_approve == {"lavagna": "review", "verdict": "approve"}, r_approve

        t_diff, r_diff = run_review(
            binary,
            repo,
            ["review"],
            {
                "verdict": "changes",
                "diff": [{"path": "main.go", "side": "new", "lines": "2", "tag": "drift", "comment": "Avoid println"}],
                "acs": {"AC-1": "pass"},
            },
        )
        assert r_diff["verdict"] == "changes" and r_diff["diff"][0]["tag"] == "drift", r_diff

        t_spec, r_spec = run_review(
            binary,
            repo,
            ["spec", "spec.md"],
            {
                "verdict": "comment",
                "doc": [{"file": "spec.md", "lines": "3", "quote": "Keep it stateless.", "tag": "fix", "comment": "Clarify temp crop cleanup"}],
                "choices": {"model": "one"},
            },
        )
        assert r_spec["choices"] == {"model": "one"}, r_spec

        t_bench, r_bench = run_review(binary, repo, ["bench", "eval.json"], {"verdict": "approve"})
        assert r_bench == {"lavagna": "review", "verdict": "approve"}, r_bench

        measured = {
            "help": count(help_text),
            "diff_approve": count(t_approve),
            "diff_with_comments": count(t_diff),
            "spec_with_quote_and_choice": count(t_spec),
            "bench_approve": count(t_bench),
        }

    checks = {
        name: {"tokens": measured[name]["tokens"], "limit": limit, "pass": measured[name]["tokens"] <= limit}
        for name, limit in LIMITS.items()
    }
    print(json.dumps({"tokenizer": "tiktoken 0.14.0 / o200k_base", "checks": checks, "measurements": measured}, indent=2))
    failed = [name for name, c in checks.items() if not c["pass"]]
    if failed:
        print("context budget exceeded: " + ", ".join(failed), file=sys.stderr)
        sys.exit(1)


if __name__ == "__main__":
    main()
