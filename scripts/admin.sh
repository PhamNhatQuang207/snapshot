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
inventory="$(ansible-inventory --list)"
hosts="$(jq -r '.admin.hosts // [] | .[]' <<<"$inventory")"
if [ -z "$hosts" ]; then
  echo "no running admin box; run make up first" >&2
  exit 1
fi

# The box is rebuilt every session and may reuse an IP with a new host key. Forget the old key
# only when the instance ID changed: on the same box, a changed key still stops SSH (that's the
# point of host key checking).
known_hosts="$HOME/.ssh/snapshot_known_hosts"
seen="$HOME/.ssh/snapshot_admin_instances" # "<ip> <instance-id>" from earlier runs
touch "$seen"
for ip in $hosts; do
  # Ansible may wrap the value as {"__ansible_unsafe": "i-..."}: take the string either way.
  id="$(jq -r --arg ip "$ip" '[._meta.hostvars[$ip].instance_id | .. | strings][0] // "unknown"' <<<"$inventory")"
  if ! grep -qx "$ip $id" "$seen"; then
    ssh-keygen -q -R "$ip" -f "$known_hosts" >/dev/null 2>&1 || true
    # One direct login (no shared connection) waits for SSH to come up and records the new box's
    # host key; every later connection, Ansible's and yours, checks against it.
    echo "==> new admin box $id at $ip: waiting for SSH and recording its host key"
    recorded=0
    for _ in $(seq 1 36); do
      if ssh -o UserKnownHostsFile="$known_hosts" -o StrictHostKeyChecking=accept-new -o ControlPath=none \
        -o BatchMode=yes -o ConnectTimeout=5 "ec2-user@$ip" true 2>/dev/null; then
        recorded=1
        break
      fi
      sleep 5
    done
    if [ "$recorded" -ne 1 ]; then # stay "new", so the next run tries to record the key again
      echo "admin box $ip did not answer SSH within 3 minutes; run make admin again" >&2
      exit 1
    fi
    # Remember the box only once its key is recorded.
    awk -v ip="$ip" '$1 != ip' "$seen" > "$seen.tmp"
    echo "$ip $id" >> "$seen.tmp"
    mv "$seen.tmp" "$seen"
  fi
done

ansible-playbook site.yml "$@"

for ip in $hosts; do
  echo "log in: ssh -o UserKnownHostsFile=$known_hosts quang@$ip"
done
