"""Test the unpacked host executable via stdio with a disposable home directory."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

exe = Path(sys.argv[1]).resolve()
version = sys.argv[2]
template = exe.with_name("connections.example.json")
profile = exe.with_name("connections.json")
assert not profile.exists() and template.is_file()
with tempfile.TemporaryDirectory() as directory:
    env = dict(os.environ, HOME=directory, USERPROFILE=directory, PATH="")
    with subprocess.Popen([exe], cwd=directory, env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True) as p:
        def send(method, params, mid=None):
            msg = dict(method=method, params=params, jsonrpc="2.0")
            if mid is not None:
                msg.update(id=mid)
            p.stdin.write(json.dumps(msg) + "\n")
            p.stdin.flush()
            if mid is not None:
                return json.loads(p.stdout.readline())["result"]

        try:
            info = send("initialize", dict(protocolVersion="2025-11-25", capabilities={},
                        clientInfo=dict(name="release-check", version="1")), 1)
            assert info["serverInfo"]["version"] == version
            send("notifications/initialized", {})
            tools = send("tools/list", {}, 2)["tools"]
            assert sorted(t["name"] for t in tools) == [
                "check_connection", "describe_table", "execute_query", "list_sites", "list_tables"]
            assert all(t["annotations"]["readOnlyHint"] for t in tools)
            query = dict(name="list_sites", arguments={})
            assert send("tools/call", query, 3)["isError"]
            config = json.loads(template.read_text())
            config["connections"][0].update(disabled=False, password="mock-test-only")
            profile.touch(mode=0o600)
            profile.write_text(json.dumps(config))
            result = send("tools/call", query, 4)
            assert not result.get("isError") and "mock-test-only" not in json.dumps(result)
            assert len(json.loads(result["content"][0]["text"])["sites"]) == 1
            print("Standalone MCP handshake, tool list and configuration reload passed", flush=True)
        finally:
            p.stdin.close()
            p.wait(timeout=5)
            profile.unlink(missing_ok=True)
