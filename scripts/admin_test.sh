#!/usr/bin/env bash
# Tests scripts/admin.sh with fake ansible commands, so it never contacts AWS or a real box.
# Usage: bash scripts/admin_test.sh
set -euo pipefail
cd "$(dirname "$0")/.."

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/bin"
# ansible-inventory prints $HOSTS_JSON; galaxy does nothing; playbook records that it ran.
cat > "$tmp/bin/ansible-inventory" <<'FAKE'
#!/usr/bin/env bash
echo "$HOSTS_JSON"
FAKE
printf '#!/usr/bin/env bash\n' > "$tmp/bin/ansible-galaxy"
# ssh-keygen and ssh record each call; ssh succeeds at once (the box "is up").
printf '#!/usr/bin/env bash\necho "$@" >> "$KEYGEN_LOG"\n' > "$tmp/bin/ssh-keygen"
printf '#!/usr/bin/env bash\necho "$@" >> "$SSH_LOG"\nexit "${SSH_EXIT:-0}"\n' > "$tmp/bin/ssh"
printf '#!/usr/bin/env bash\n' > "$tmp/bin/sleep" # no real waiting in tests
printf '#!/usr/bin/env bash\necho playbook-ran "$@"\n' > "$tmp/bin/ansible-playbook"
chmod +x "$tmp/bin/"*

failed=0
# expect <name> <exit code> <text that must appear> [VAR=value...]
expect() {
  local name="$1" want_code="$2" want="$3" code=0 output
  shift 3
  output="$(env PATH="$tmp/bin:$PATH" HOME="$tmp/home" KEYGEN_LOG="$tmp/keygen.log" SSH_LOG="$tmp/ssh.log" "$@" scripts/admin.sh 2>&1)" || code=$?
  if [ "$code" -eq "$want_code" ] && [[ "$output" == *"$want"* ]]; then
    echo "ok   $name"
  else
    echo "FAIL $name: exit $code (want $want_code), output: $output"
    failed=1
  fi
}

expect "no AWS profile is refused" 1 "set AWS_PROFILE" AWS_PROFILE= HOSTS_JSON='{}'
expect "no running box stops with a clear message" 1 "no running admin box; run make up first" \
  AWS_PROFILE=test HOSTS_JSON='{"_meta": {"hostvars": {}}, "all": {"children": ["ungrouped"]}}'
# The box's host key is forgotten only when the box is new (another EC2 instance ID), so a changed
# key on the same box still stops SSH, as host key checking should.
box() { echo "{\"admin\": {\"hosts\": [\"203.0.113.9\"]}, \"_meta\": {\"hostvars\": {\"203.0.113.9\": {\"instance_id\": {\"__ansible_unsafe\": \"$1\"}}}}}"; }
mkdir -p "$tmp/home/.ssh"
rm -f "$tmp/keygen.log"
expect "a new box runs the playbook and prints the ssh command" 0 "ssh -o UserKnownHostsFile=" AWS_PROFILE=test HOSTS_JSON="$(box i-new)"
if ! grep -q -- "-R 203.0.113.9" "$tmp/keygen.log" 2>/dev/null; then echo "FAIL a new box should have its old host key forgotten"; failed=1; else echo "ok   a new box has its old host key forgotten"; fi
if ! grep -q -- "StrictHostKeyChecking=accept-new" "$tmp/ssh.log" 2>/dev/null; then echo "FAIL a new box should have its host key recorded by one direct SSH login"; failed=1; else echo "ok   a new box has its host key recorded"; fi
if ! grep -qx "203.0.113.9 i-new" "$tmp/home/.ssh/snapshot_admin_instances"; then echo "FAIL the instance ID should be saved as plain text"; failed=1; else echo "ok   the instance ID is saved as plain text"; fi
rm -f "$tmp/keygen.log" "$tmp/ssh.log"
expect "the same box runs the playbook" 0 "playbook-ran" AWS_PROFILE=test HOSTS_JSON="$(box i-new)"
if [ -s "$tmp/keygen.log" ] || [ -s "$tmp/ssh.log" ]; then echo "FAIL the same box must keep its host key"; failed=1; else echo "ok   the same box keeps its host key"; fi
# A new box that never answers SSH must stop the run and stay "new", so the next run tries again
# to record its key (instead of strict checking failing forever).
expect "a new box that never answers SSH stops the run" 1 "did not answer SSH" AWS_PROFILE=test SSH_EXIT=255 HOSTS_JSON="$(box i-slow)"
if grep -q "i-slow" "$tmp/home/.ssh/snapshot_admin_instances"; then echo "FAIL an unreachable new box must not be remembered"; failed=1; else echo "ok   an unreachable new box is not remembered"; fi
exit "$failed"
