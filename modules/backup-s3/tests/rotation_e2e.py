"""Exercise initial apply, failed rotation and recovery against loopback fixtures.

Run with the Terraform or OpenTofu executable and a CLI configuration for a
filesystem provider mirror. The mirror must have the pinned AWS provider and
an Unrent provider built from this checkout. Requires age-keygen.
"""

import argparse
import hashlib
import html
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import threading
from urllib.parse import parse_qs

SERVER_ID = "agt_1234567890abcdef"
ORG = "org_0123456789abcdef"
BUCKET = "module-e2e-backup"
ROLE = "arn:aws:iam::123456789012:role/archive"
REGION = "eu-west-2"
ACCOUNT = "123456789012"


class Fixture(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def reply(self, body, status=200, content_type="application/json"):
        payload = (json.dumps(body) if content_type == "application/json" else body).encode()
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(payload)))
        self.end_headers()
        self.wfile.write(payload)

    def cloudformation(self, action, markup=""):
        self.reply(
            f'<{action}Response xmlns="http://cloudformation.amazonaws.com/doc/2010-05-15/">'
            f"<{action}Result>{markup}</{action}Result></{action}Response>",
            content_type="text/xml",
        )

    def do_GET(self):
        if self.path == "/v1/me":
            self.reply({
                "kind": "token", "role": "owner", "scopes": ["read", "manage"],
                "org": {"id": ORG, "status": "active"},
            })
        elif self.path.endswith("/storage-targets"):
            target = self.server.target
            self.reply({
                "servers": [{"agent_id": SERVER_ID, "recipient": self.server.recipient}],
                "targets": [target] if target else [],
            })
            if target and target["state"] == "testing":
                target["state"] = "ok"
            elif target and target["state"] == "ok":
                self.server.verified_job = target["jobs"]["set"]
        elif "/jobs/" in self.path:
            self.reply({"job_id": self.path.split("/")[-1], "state": "succeeded", "finished": True})
        else:
            self.send_error(404)

    def do_POST(self):
        raw = self.rfile.read(int(self.headers["Content-Length"]))
        events = self.server.events
        if self.path.endswith("/storage-targets"):
            assert b"fixture-access-" not in raw and b"fixture-secret-" not in raw
            data = json.loads(raw)
            attempt = sum(event[0] == "install" for event in events) + 1
            job = f"job_{attempt:026}"
            events.append(("install", attempt, data.get("credential_rotation")))
            fields = ("id", "agent_id", "provider", "bucket", "region", "prefix", "endpoint")
            self.server.target = {key: data.get(key) for key in fields}
            self.server.target.update(
                state="failed" if self.server.fail_probe else "testing", jobs={"set": job},
            )
            self.reply({"job_id": job}, 201)
        elif self.headers.get("X-Amz-Target", "").endswith(".GetSecretValue"):
            arn = json.loads(raw)["SecretId"]
            key = arn.rsplit(":", 1)[-1]
            self.reply({
                "ARN": arn, "Name": key, "VersionId": hashlib.sha256(key.encode()).hexdigest()[:32],
                "SecretString": json.dumps({
                    "access_key_id": "fixture-access-" + key, "secret_access_key": "fixture-secret-" + key,
                }),
                "VersionStages": ["AWSCURRENT"],
            })
        else:
            self.stack_request(parse_qs(raw.decode()))

    def stack_request(self, form):
        action = form["Action"][0]
        name = form["StackName"][0]
        stacks = self.server.stacks
        if action == "CreateStack":
            arn = f"arn:aws:cloudformation:{REGION}:{ACCOUNT}:stack/{name}/00000000-0000-4000-8000-000000000001"
            stacks[arn] = {
                "name": name, "template": form["TemplateBody"][0], "status": "CREATE_COMPLETE",
                "secret": f"arn:aws:secretsmanager:{REGION}:{ACCOUNT}:secret:{name}-ABC123",
            }
            self.cloudformation(action, f"<StackId>{arn}</StackId>")
            return
        stack = stacks[name]
        if action == "DescribeStacks":
            outputs = ""
            if stack["name"] != f"unrent-archive-{BUCKET}":
                outputs = (
                    "<Capabilities><member>CAPABILITY_IAM</member></Capabilities>"
                    "<Outputs><member><OutputKey>SecretArn</OutputKey>"
                    f'<OutputValue>{stack["secret"]}</OutputValue></member></Outputs>'
                )
            self.cloudformation(
                action,
                f'<Stacks><member><StackId>{name}</StackId><StackName>{stack["name"]}</StackName>'
                "<CreationTime>2026-11-27T00:00:00Z</CreationTime>"
                f'<RoleARN>{ROLE}</RoleARN><StackStatus>{stack["status"]}</StackStatus>{outputs}</member></Stacks>',
            )
        elif action == "GetTemplate":
            self.cloudformation(action, f'<TemplateBody>{html.escape(stack["template"])}</TemplateBody>')
        elif action == "GetStackPolicy":
            self.cloudformation(action)
        elif action == "DeleteStack":
            self.server.events.append(("deleted", stack["name"], self.server.verified_job))
            stack["status"] = "DELETE_COMPLETE"
            self.cloudformation(action)
        else:
            self.send_error(404)


def exercise(engine, cli_config, directory, stub):
    module = Path(__file__).resolve().parents[1]
    for name in ("main.tf", "variables.tf", "versions.tf"):
        shutil.copy(module / name, directory / name)
    addr = f"http://127.0.0.1:{stub.server_port}"
    (directory / "provider.tf").write_text(f'''
provider "aws" {{
  region                      = "{REGION}"
  access_key                  = "TESTONLYACCESS"
  secret_key                  = "test-fixture-secret"
  skip_credentials_validation = true
  skip_metadata_api_check     = true
  skip_requesting_account_id  = true
  skip_region_validation      = true
  endpoints {{
    cloudformation = "{addr}"
    secretsmanager = "{addr}"
  }}
}}
provider "unrent" {{
  api_url             = "{addr}"
  allow_insecure_http = true
  token               = "unrent_fixture"
  job_timeout         = "5s"
}}
''')
    env = {name: value for name, value in os.environ.items() if not name.startswith(("AWS_", "TF_", "TOFU_"))}
    env.update(TF_CLI_CONFIG_FILE=str(cli_config.resolve()), AWS_EC2_METADATA_DISABLED="true")

    def run(arguments, expected=0):
        result = subprocess.run(
            [engine, *arguments, "-no-color"], cwd=directory, capture_output=True, text=True, env=env, timeout=160,
        )
        output = result.stdout + result.stderr
        if result.returncode != expected:
            raise RuntimeError(f"{arguments[0]} returned {result.returncode}, expected {expected}\n{output}")
        return output

    def check_state():
        state = (directory / "terraform.tfstate").read_text()
        assert "fixture-access-" not in state and "fixture-secret-" not in state

    apply = [
        "apply", "-auto-approve", f"-var=bucket_name={BUCKET}", f"-var=region={REGION}",
        f"-var=cloudformation_role_arn={ROLE}", f'-var=server_ids=["{SERVER_ID}"]',
    ]
    run(["init", "-backend=false"])
    run(apply)
    check_state()
    old_stack = next(stack["name"] for stack in stub.stacks.values() if stack["name"] != f"unrent-archive-{BUCKET}")
    print("Initial apply passed without a plaintext credential in state.", flush=True)

    apply += [f'-var=credential_generations={{"{SERVER_ID}"=1}}']
    stub.fail_probe = True
    run(["plan", "-out=rotation-plan", *apply[2:]])
    plan = run(["show", "-json", "rotation-plan"])
    assert "fixture-access-" not in plan and "fixture-secret-" not in plan
    failure = run(["apply", "rotation-plan"], expected=1)
    assert "storage target verification failed" in failure
    assert ("install", 2, True) in stub.events and not any(event[0] == "deleted" for event in stub.events), stub.events
    check_state()
    print("Rejected credentials left the previous stack active.", flush=True)

    stub.fail_probe = False
    run(apply)
    assert stub.events.index(("install", 3, True)) < stub.events.index(("deleted", old_stack, f"job_{3:026}")), stub.events
    check_state()
    print("Verified retry retired the previous stack.", flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("engine", help="Terraform or OpenTofu executable")
    parser.add_argument("cli_config", type=Path, help="CLI configuration for a local provider mirror")
    options = parser.parse_args()
    engine = str(Path(options.engine).resolve()) if "/" in options.engine else options.engine
    key = subprocess.run(["age-keygen"], text=True, capture_output=True, check=True)
    with (
        ThreadingHTTPServer(("127.0.0.1", 0), Fixture) as stub,
        tempfile.TemporaryDirectory(prefix="unrent-rotation-apply-") as directory,
    ):
        stub.recipient = key.stderr.strip().split()[-1]
        stub.events, stub.stacks, stub.target = [], {}, None
        stub.fail_probe = False
        stub.verified_job = None
        threading.Thread(target=stub.serve_forever, daemon=True).start()
        try:
            exercise(engine, options.cli_config, Path(directory), stub)
        finally:
            stub.shutdown()


if __name__ == "__main__":
    main()
