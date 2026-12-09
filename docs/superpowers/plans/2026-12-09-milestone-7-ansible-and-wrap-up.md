# Milestone 7: Ansible Admin Box and Project Wrap-up Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. `CLAUDE.md` rules take precedence: inside this approved plan, work without pausing after every step, but **ASK** before every push, `make up`/`make down`, `terraform apply`, and any other AWS change.

**Goal:** A Terraform-built admin EC2 box that Ansible hardens and turns into a kubectl/helm/psql jump host, proven locally, in CI and on AWS, followed by the project's final wrap-up docs.

**Architecture:** `infra/env/admin.tf` adds a `t3.micro` in a public subnet (SSH from the owner's IP only, IAM role with an EKS access entry, RDS ingress). `ansible/` holds a playbook with four roles (`base`, `hardening`, `tools`, `kubeconfig`) that finds the box through the `amazon.aws.aws_ec2` dynamic inventory. `scripts/test-ansible.sh` runs the same playbook twice against a systemd Amazon Linux 2023 container to prove convergence and idempotency.

**Tech Stack:** Terraform (aws ~> 6.59, http ~> 3.6), ansible-core 2.22, ansible-lint 26, collections amazon.aws 12.1, ansible.posix 2.2, community.docker 5.4, community.general 14.1, kubectl v1.37.4, helm v4.3.3, Docker.

**Spec:** `docs/superpowers/specs/2026-12-09-milestone-7-ansible-and-wrap-up-design.md`

## Global Constraints

- Instance type `t3.micro` only (AWS Free plan). Tags: `Name = snapshot-admin`, `role = admin`, plus provider default `project = snapshot`.
- SSH ingress only from `<owner IP>/32` (from `https://checkip.amazonaws.com`); never `0.0.0.0/0`.
- Region `ap-southeast-1`; AWS profile `quang-son-free-acc` for every AWS call.
- Second playbook run must report `changed=0`.
- No secrets, private keys, plan or state files committed (`git status` before every commit).
- Commits as `PhamNhatQuang207`, ending with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Branch `milestone-7`; PR into `main` only after the owner says yes.
- Ask before `make up`, `make down`, push, PR.

## Review Focus

1. **Owner's IP changes between sessions** (home vs café): the next `make up` must update the SSH rule in place, not fail. Covered by the `data "http"` lookup on every plan (Task 1 note).
2. **Rebuilt box reuses a public IP the laptop has seen before** with a different host key: `make admin` must not fail on a stale `known_hosts` entry. Task 3 uses a dedicated known-hosts file that `make admin` clears for the box's IP before running.
3. **`make admin` run with no box up** (forgot `make up`): it must stop with a clear message, not "0 hosts, success". Task 3 test.
4. **Hardening locks the owner out**: sshd config must be validated (`sshd -t`) before restart, and `AllowUsers` must include both `ec2-user` and the admin user. Task 2 test checks both users can still log in to the container over SSH.
5. **`make down` leaves the key pair behind** so the next `make up` collides: `verify-clean.sh` checks `snapshot-*` key pairs. Task 1 test.

---

### Task 1: Admin box in Terraform

**Files:**
- Create: `infra/env/admin.tf`
- Modify: `infra/env/versions.tf` (add `http = { source = "hashicorp/http", version = "~> 3.6" }`), `infra/env/variables.tf`, `infra/env/outputs.tf`, `scripts/verify-clean.sh`, `scripts/verify-clean_test.sh`

**Interfaces:**
- Produces: instance tags `project=snapshot`, `role=admin` (Task 3 inventory filters on them); output `admin_public_ip`; variable `admin_ssh_public_key_path` (default `~/.ssh/id_ed25519.pub`); IAM role `snapshot-admin` with EKS access entry (`AmazonEKSClusterAdminPolicy`, cluster scope); RDS SG ingress 5432 from `aws_security_group.admin`.

- [x] **Step 1: Write the failing verify-clean test.** In `scripts/verify-clean_test.sh`, following its existing fake-`aws` pattern, add a case where the fake `aws ec2 describe-key-pairs` returns `snapshot-admin` and assert the script exits non-zero and prints `Key pairs`; and a clean case where it returns nothing.
- [x] **Step 2: Run** `bash scripts/verify-clean_test.sh`. Expected: the new case FAILS.
- [x] **Step 3: Add** `check "Key pairs" aws ec2 describe-key-pairs --filters Name=key-name,Values='snapshot-*' --query 'KeyPairs[].KeyName' --output text` to `scripts/verify-clean.sh`.
- [x] **Step 4: Run** `bash scripts/verify-clean_test.sh`. Expected: all PASS.
- [x] **Step 5: Write `infra/env/admin.tf`:** `data "aws_ssm_parameter"` for `/aws/service/ami-amazon-linux-latest/al2023-ami-kernel-default-x86_64`; `data "http" "my_ip"` (checkip, `chomp` the body); `aws_key_pair` `snapshot-admin` from `file(pathexpand(var.admin_ssh_public_key_path))`; `aws_security_group` `admin` (VPC, no inline rules) + ingress 22 from `"${chomp(data.http.my_ip.response_body)}/32"` + egress all; `aws_vpc_security_group_ingress_rule` `db_from_admin` 5432 on `aws_security_group.db`; IAM role (EC2 trust) with inline policy `eks:DescribeCluster` on `module.eks.cluster_arn` and `secretsmanager:GetSecretValue` on the two DB secrets' ARNs; instance profile; `aws_eks_access_entry` + `aws_eks_access_policy_association` (`arn:aws:eks::aws:cluster-access-policy/AmazonEKSClusterAdminPolicy`, `access_scope { type = "cluster" }`); `aws_instance` `t3.micro`, `module.vpc.public_subnets[0]`, `associate_public_ip_address = true`, `metadata_options { http_tokens = "required" }`, `root_block_device { encrypted = true, delete_on_termination = true }`. Short *why* comments, as in the other files.
- [x] **Step 6: Add** variable `admin_ssh_public_key_path` and output `admin_public_ip`.
- [x] **Step 7: Verify** in `infra/env`: `terraform fmt -check && terraform init -backend=false -input=false >/dev/null && terraform validate && tflint`. Expected: no errors.
- [x] **Step 8: Commit** `feat(infra): admin EC2 box with SSH from the owner's IP, EKS access and RDS reach`.

### Task 2: Ansible skeleton, local test harness, `base` and `hardening` roles

**Files:**
- Create: `ansible/ansible.cfg`, `ansible/requirements.yml`, `ansible/site.yml`, `ansible/group_vars/all.yml`, `ansible/roles/base/{tasks,handlers}/main.yml`, `ansible/roles/hardening/{tasks,handlers,templates}/…`, `ansible/tests/Dockerfile`, `ansible/tests/inventory.yml`, `scripts/test-ansible.sh`, `.ansible-lint` (if needed for exclusions)

**Interfaces:**
- Produces: `site.yml` plays on group `admin`, `become: true`, roles in order `base, hardening, tools, kubeconfig`; variable `admin_user: quang`, `admin_ssh_public_key` (from `lookup('file', '~/.ssh/id_ed25519.pub')` in `group_vars/all.yml`); `scripts/test-ansible.sh` (no args; exit 0 only if converge + idempotency + checks pass). Tasks needing AWS are tagged `aws`.
- `ansible/tests/inventory.yml`: group `admin` with host `snapshot-ansible-test`, `ansible_connection: community.docker.docker`.

- [x] **Step 1: Write the harness first.** `ansible/tests/Dockerfile`: `FROM amazonlinux:2023`, install `systemd openssh-server openssh-clients sudo python3 shadow-utils procps-ng`, create `ec2-user` with `~/.ssh/authorized_keys` placeholder dir, `CMD ["/sbin/init"]`. `scripts/test-ansible.sh`: build image, run `--privileged --cgroupns=host -v /sys/fs/cgroup:/sys/fs/cgroup:rw --name snapshot-ansible-test -d`, wait for `systemctl is-system-running` (`running` or `degraded`), `trap` removes the container; run `ansible-playbook -i ansible/tests/inventory.yml ansible/site.yml --skip-tags aws` twice, fail unless the second recap shows `changed=0` and `failed=0`; then `docker exec` checks: `sshd -T` contains `passwordauthentication no` and `permitrootlogin no`; `id quang`; `sudo -l -U quang` shows `NOPASSWD: ALL`; `systemctl is-enabled dnf-automatic.timer`; `psql --version`; (Task 3 adds tool checks). Also an SSH login check: copy the laptop public key into `ec2-user`'s `authorized_keys`, and `docker exec` `ssh -o BatchMode=yes` from inside the container to `quang@localhost` and `ec2-user@localhost` using a throwaway key generated in the scratch dir: both must succeed (Review Focus 4).
- [x] **Step 2: Run** `scripts/test-ansible.sh`. Expected: FAIL (no `site.yml`).
- [x] **Step 3: Install tooling** on the laptop: `pipx install ansible-core==2.22.1 && pipx inject ansible-core boto3 botocore && pipx install ansible-lint==26.11.1`; `ansible-galaxy collection install -r ansible/requirements.yml` (pins: `amazon.aws 12.1.0`, `ansible.posix 2.2.2`, `community.docker 5.4.1`, `community.general 14.1.0`).
- [x] **Step 4: Implement** `ansible.cfg` (`inventory = inventory/aws_ec2.yml`, `remote_user = ec2-user`, `roles_path = roles`, `interpreter_python = auto_silent`, `ssh_args` with `-o UserKnownHostsFile=~/.ssh/snapshot_known_hosts -o StrictHostKeyChecking=accept-new`), `site.yml`, `group_vars/all.yml`. `base`: `dnf` packages `git jq tmux postgresql17` (fall back to the newest `postgresqlNN` AL2023 offers; RDS is 17), `community.general.timezone` `Asia/Ho_Chi_Minh`, `user` `quang` in group `wheel`, `ansible.posix.authorized_key`, sudoers drop-in `/etc/sudoers.d/90-quang` with `validate: visudo -cf %s`. `hardening`: template `/etc/ssh/sshd_config.d/10-snapshot.conf` (`PasswordAuthentication no`, `KbdInteractiveAuthentication no`, `PermitRootLogin no`, `MaxAuthTries 3`, `AllowUsers ec2-user {{ admin_user }}`) with `validate: /usr/sbin/sshd -t -f %s`, handler `restart sshd`; `dnf-automatic` with `/etc/dnf/automatic.conf` `upgrade_type = security`, `apply_updates = yes`; enable `dnf-automatic.timer`.
- [x] **Step 5: Run** `scripts/test-ansible.sh` and `cd ansible && ansible-lint`. Expected: both PASS (second run `changed=0`).
- [x] **Step 6: Commit** `feat(ansible): base and hardening roles with a local idempotency test`.

### Task 3: `tools` and `kubeconfig` roles, `make admin`, CI, learning note 20 (pre-proof)

**Files:**
- Create: `ansible/roles/tools/tasks/main.yml`, `ansible/roles/tools/defaults/main.yml`, `ansible/roles/kubeconfig/tasks/main.yml`, `ansible/inventory/aws_ec2.yml`, `scripts/admin.sh`, `.github/workflows/ansible.yml`, `docs/learn/20-ansible.md`
- Modify: `scripts/test-ansible.sh`, `Makefile`, `README.md` (Ansible section + laptop install), `.gitignore` if needed

**Interfaces:**
- Consumes: Task 1 tags and output; Task 2 `site.yml`, `admin_user`, harness.
- Produces: `make admin` → `scripts/admin.sh`.

- [x] **Step 1: Extend the harness** with checks `kubectl version --client` contains `v1.37.4` and `helm version --short` starts with `v4.3.3`, `aws --version` succeeds. Add a test case for `scripts/admin.sh` with no running box (Review Focus 3): put a fake `ansible-inventory` printing `{"admin": {"hosts": []}}` first on `PATH` and assert `scripts/admin.sh` exits non-zero with `no running admin box; run make up first`. Keep it in `scripts/test-ansible.sh` or a small `scripts/admin_test.sh` (builder's call).
- [x] **Step 2: Run** the tests. Expected: FAIL.
- [x] **Step 3: Implement** `tools` defaults `kubectl_version: v1.37.4`, `helm_version: v4.3.3`, `arch: amd64`; `get_url` kubectl to `/usr/local/bin/kubectl` (mode `0755`) with `checksum: sha256:https://dl.k8s.io/release/{{ kubectl_version }}/bin/linux/amd64/kubectl.sha256`; helm tarball with `checksum: sha256:https://get.helm.sh/helm-{{ helm_version }}-linux-amd64.tar.gz.sha256sum`, `unarchive` to a versioned dir with `creates:`, copy binary to `/usr/local/bin/helm`; `command: aws --version` with `changed_when: false`. `kubeconfig` (tagged `aws`, `become_user: "{{ admin_user }}"`): run `aws eks update-kubeconfig --name snapshot --region ap-southeast-1 --kubeconfig /home/{{ admin_user }}/.kube/config.new`, then `copy remote_src` to `config` (mode `0600`) so "changed" only reports a real difference; then `kubectl get --raw /readyz` with `changed_when: false` as a smoke check. Inventory `aws_ec2.yml`: plugin `amazon.aws.aws_ec2`, `regions: [ap-southeast-1]`, filters `tag:project: snapshot`, `tag:role: admin`, `instance-state-name: running`, `hostnames: [ip-address]`, `keyed_groups`/`groups` putting matches in `admin`. `scripts/admin.sh`: `cd ansible`, require `AWS_PROFILE`, `ansible-galaxy collection install -r requirements.yml >/dev/null`, read hosts via `ansible-inventory --list`, exit 1 with the message above if none, `ssh-keygen -R <ip> -f ~/.ssh/snapshot_known_hosts` for each (Review Focus 2), wait for port 22 (max 3 min), then `ansible-playbook site.yml "$@"`. Makefile target `admin: ; @scripts/admin.sh`. CI `ansible.yml` (paths `ansible/**`, `scripts/test-ansible.sh`, the workflow): setup-python 3.13, `pip install ansible-core==2.22.1 ansible-lint==26.11.1`, install collections, `ansible-lint`, `scripts/test-ansible.sh`. Pin actions by SHA like the other workflows.
- [x] **Step 4: Run** `scripts/test-ansible.sh`, the `admin.sh` test, `cd ansible && ansible-lint`. Expected: PASS, second run `changed=0`.
- [x] **Step 5: Write** `docs/learn/20-ansible.md` (What it is / Why big tech uses it / How it's wired here / Interview talking points / How to tear down; Terraform vs Ansible; agentless, idempotency, inventory; where it fits in container-heavy companies; SSM and Packer as production alternatives). Leave an "AWS proof" heading to fill in Task 4. Add README Ansible section (install, `make admin`, SSH command `ssh quang@$(terraform -chdir=infra/env output -raw admin_public_ip)`).
- [x] **Step 6: Commit** `feat(ansible): tools and kubeconfig roles, make admin, CI and learning note`.

### Task 4: AWS proof (ASK before `make up` and `make down`)

- [x] **Step 1:** Ask the owner; then `AWS_PROFILE=quang-son-free-acc make up`.
- [x] **Step 2:** `AWS_PROFILE=quang-son-free-acc make admin` twice. Expected: first run converges with `failed=0`; second run `changed=0`.
- [x] **Step 3:** SSH as `quang`: `kubectl get nodes` (3 Ready), `kubectl -n snapshot get pods` (all Running), `helm list -A`, `aws secretsmanager get-secret-value` for the post-service DB secret then `psql "<url>" -c 'select 1'`. Then from the laptop `ssh -o PubkeyAuthentication=no -o PreferredAuthentications=password quang@<ip>` must be refused (`Permission denied (publickey)`).
- [x] **Step 4:** Fix anything found (TDD where the local harness can reproduce it), re-run Steps 2–3.
- [x] **Step 5:** Ask the owner; then `AWS_PROFILE=quang-son-free-acc make down`. Expected: `verify-clean` reports nothing billable, including no `snapshot-*` key pairs.
- [x] **Step 6:** Record results (timings, outputs) in the "AWS proof" section of note 20. Commit `docs: record Milestone 7 AWS proof`.

### Task 5: Wrap-up docs

**Files:**
- Create: `docs/learn/21-how-prod-would-differ.md`, `docs/learn/22-career-roadmap.md`
- Modify: `docs/learn/00-overview.md`, `README.md`, `CLAUDE.md`

- [x] **Step 1:** Note 21: a table *lab choice → why here → what production does*, gathered from notes 01–20 and the Terraform comments (no domain/ACM and HTTP to ALB, public EKS endpoint, single NAT, spot-only nodes, RDS without backups/Multi-AZ, ephemeral Loki/Tempo, one Grafana with a generated password, checkov soft-fail, SSH bastion vs SSM, cluster-admin box, no WAF, one region, Free-plan instance limits). Standard headings.
- [x] **Step 2:** Note 22: skills covered, mapped to DevOps/platform job requirements; what to learn next (e.g. Kubernetes operators, service mesh, policy as code, cost/FinOps, incident response); certifications worth considering (e.g. AWS SAA, CKA, Terraform Associate) with one line on each and a suggested order.
- [x] **Step 3:** `00-overview.md`: full notes index 00–22 and "Project status: complete (2026-12-…)".
- [x] **Step 4:** README: Status → all milestones complete; a **demo walkthrough script** (10–15 min: `make up`, tour of the app, Argo CD, Grafana dashboard, HPA demo, kill-pod demo, `make admin` + SSH + kubectl/psql, `make down` + `verify-clean`, with one line on what to say at each step); **"Before the free credits end (2027-02-17)"** section: delete ECR images and repos (`aws ecr delete-repository --force` for the 4 repos), empty the versioned state bucket (all versions and delete markers), `terraform -chdir=infra/bootstrap destroy`, then disable the GitHub Actions workflows (they will fail without the role) or archive the repo. Update layout and learning-note links.
- [x] **Step 5:** CLAUDE.md: add Milestone 7 to completed milestones, "Remaining milestones: none, project complete", add `ansible/` to the layout, add the Ansible rows to the command table, point "Latest plan" here.
- [x] **Step 6:** Commit `docs: complete Milestone 7 and wrap up the project`.

### Task 6: Final architecture diagram

- [x] **Step 1:** Using the `archify` skill, redraw the AWS overview (`.archify/architecture-snapshot-*`) to the final architecture (all of `infra/env` including the admin box, Lambda, Cognito, CloudFront `/media/*`, observability, bootstrap layer), English and Vietnamese, passing Archify's validate/check gates. Check the delivery-flow diagram against `.github/workflows/` and only redraw it if it is wrong.
- [x] **Step 2:** Update `.archify/index.html` and README diagram links; remove superseded diagram folders.
- [x] **Step 3:** Commit `docs(archify): final AWS architecture diagram (EN + VI)`.

### Task 7: Final verification and PR (ASK before push)

- [x] **Step 1:** Run `terraform fmt -check -recursive` + `validate` + `tflint` in `infra/env`, `bash scripts/verify-clean_test.sh`, `scripts/test-ansible.sh`, `cd ansible && ansible-lint`. Expected: all pass.
- [x] **Step 2:** One whole-branch code review (superpowers:requesting-code-review); fix findings.
- [ ] **Step 3:** `git status` (no state/plan/secret files), ask the owner, then `git push -u origin milestone-7` and `gh pr create --base main`.
