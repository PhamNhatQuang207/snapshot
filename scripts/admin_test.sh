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
printf '#!/usr/bin/env bash\necho playbook-ran "$@"\n' > "$tmp/bin/ansible-playbook"
chmod +x "$tmp/bin/"*

failed=0
# expect <name> <exit code> <text that must appear> [VAR=value...]
expect() {
  local name="$1" want_code="$2" want="$3" code=0 output
  shift 3
  output="$(env PATH="$tmp/bin:$PATH" "$@" scripts/admin.sh 2>&1)" || code=$?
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
exit "$failed"
