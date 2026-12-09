#!/usr/bin/env bash
# `make admin`: configure the admin EC2 box with Ansible (after `make up`).
# Extra arguments go to ansible-playbook, e.g. `scripts/admin.sh --check --diff`.
set -euo pipefail
cd "$(dirname "$0")/../ansible"
export ANSIBLE_CONFIG="$PWD/ansible.cfg"

if [ -z "${AWS_PROFILE:-}" ]; then
  echo "set AWS_PROFILE (the Snapshot account's profile) first" >&2
  exit 1
fi

ansible-galaxy collection install -r requirements.yml >/dev/null

# Which boxes does AWS report? An empty answer would otherwise be a silent "success" on 0 hosts.
hosts="$(ansible-inventory --list | jq -r '.admin.hosts // [] | .[]')"
if [ -z "$hosts" ]; then
  echo "no running admin box; run make up first" >&2
  exit 1
fi

known_hosts="$HOME/.ssh/snapshot_known_hosts"
for ip in $hosts; do
  # A rebuilt box can reuse an IP with a new host key: forget the old key for this IP.
  [ -f "$known_hosts" ] && ssh-keygen -q -R "$ip" -f "$known_hosts" >/dev/null 2>&1 || true
  echo "==> waiting for SSH on $ip"
  for _ in $(seq 1 36); do
    if timeout 5 bash -c "</dev/tcp/$ip/22" 2>/dev/null; then break; fi
    sleep 5
  done
done

ansible-playbook site.yml "$@"
