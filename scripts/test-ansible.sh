#!/usr/bin/env bash
# Tests the Ansible playbook for free: runs ansible/site.yml against an Amazon Linux 2023 container
# (systemd + sshd, like the admin EC2 box), runs it again and requires changed=0 (idempotent),
# then checks the box ended up hardened and usable. AWS-only tasks (tag "aws") are skipped.
# Usage: scripts/test-ansible.sh
set -euo pipefail
cd "$(dirname "$0")/.."

name=snapshot-ansible-test
tmp="$(mktemp -d)"
cleanup() { [ -n "${KEEP:-}" ] || docker rm -f "$name" >/dev/null 2>&1 || true; rm -rf "$tmp"; } # KEEP=1 leaves the box running to debug
trap cleanup EXIT

echo "==> build and boot the test box"
docker build -q -t "$name" ansible/tests >/dev/null
docker rm -f "$name" >/dev/null 2>&1 || true
docker run -d --name "$name" --privileged --cgroupns=host -v /sys/fs/cgroup:/sys/fs/cgroup:rw "$name" >/dev/null
for _ in $(seq 1 30); do
  state="$(docker exec "$name" systemctl is-system-running 2>/dev/null || true)"
  [[ "$state" == running || "$state" == degraded ]] && break
  sleep 1
done

# A throwaway key stands in for the laptop's key: the playbook installs it for the admin user,
# and ec2-user gets it as EC2 would from the key pair.
ssh-keygen -q -t ed25519 -N '' -f "$tmp/id" -C ansible-test
docker cp "$tmp/id.pub" "$name:/home/ec2-user/.ssh/authorized_keys"
docker exec "$name" bash -c 'chown ec2-user: /home/ec2-user/.ssh/authorized_keys && chmod 600 /home/ec2-user/.ssh/authorized_keys'
docker cp "$tmp/id" "$name:/root/test-key"
docker exec "$name" bash -c 'install -d -m 700 /root/.ssh && cp /home/ec2-user/.ssh/authorized_keys /root/.ssh/ && chmod 600 /root/.ssh/authorized_keys' 

run() {
  ANSIBLE_CONFIG=ansible/ansible.cfg ansible-playbook -i ansible/tests/inventory.yml ansible/site.yml \
    --skip-tags aws -e "admin_ssh_public_key='$(cat "$tmp/id.pub")'" "$@"
}

# A later role failing must not leave hardening written but not applied: Ansible drops pending
# handlers (the sshd restart) when a play fails. Break the kubectl download on purpose first.
echo "==> first run, failing in a later role on purpose"
if run -e tools_kubectl_version=v0.0.0-missing > "$tmp/run0.log" 2>&1; then
  echo "FAIL: the deliberately broken run succeeded" >&2
  exit 1
fi
echo "==> converge"
run > "$tmp/run1.log" || { cat "$tmp/run1.log"; exit 1; }
tail -3 "$tmp/run1.log"
echo "==> second run (must change nothing)"
run > "$tmp/run2.log" || { cat "$tmp/run2.log"; exit 1; }
recap="$(grep -A1 'PLAY RECAP' "$tmp/run2.log" | tail -1)"
echo "$recap"
if [[ "$recap" != *"changed=0"* || "$recap" != *"failed=0"* ]]; then
  grep -B2 -E '^changed:' "$tmp/run2.log" || true
  echo "FAIL: second run is not idempotent" >&2
  exit 1
fi

failed=0
check() { # check <description> <command run inside the box>
  if docker exec "$name" bash -c "$2" >/dev/null 2>&1; then echo "ok   $1"; else echo "FAIL $1"; failed=1; fi
}
echo "==> checks"
check "password login is off" "sshd -T | grep -qx 'passwordauthentication no'"
check "root login is off" "sshd -T | grep -qx 'permitrootlogin no'"
check "admin user exists" "id quang"
check "admin user has passwordless sudo" "sudo -l -U quang | grep -q 'NOPASSWD: ALL'"
check "security updates timer is enabled" "systemctl is-enabled dnf-automatic.timer"
check "psql is installed" "psql --version"
check "kubectl v1.37.4 is installed" "kubectl version --client | grep -q 'v1.37.4'"
check "helm v4.3.3 is installed" "helm version --short | grep -q '^v4.3.3'"
check "AWS CLI v2 is installed" "aws --version | grep -q 'aws-cli/2'"
ssh_as() { echo "ssh -i /root/test-key -o BatchMode=yes -o StrictHostKeyChecking=no $1@localhost true"; }
check "admin user can still log in over SSH" "$(ssh_as quang)"
check "ec2-user can still log in over SSH" "$(ssh_as ec2-user)"
check "running sshd refuses root, even with a valid key" "! $(ssh_as root)"
exit "$failed"
