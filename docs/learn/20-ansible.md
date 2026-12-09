# 20. Ansible and the Admin Box

## What it is

**Ansible configures servers.** You describe how a machine should look (which users exist, which packages are installed, which config files sit where) in YAML files called **playbooks**. Ansible connects to the machine over SSH and changes only what doesn't match yet.

Analogy: **Terraform builds the house** (the EC2 instance, its network, its firewall). **Ansible furnishes it** (users, keys, locks, tools). Terraform talks to the AWS API; Ansible talks to the machine itself.

Three ideas carry the whole tool:

- **Agentless:** nothing to install on the target. Ansible needs only SSH and Python there (Amazon Linux has both). Older tools (Puppet, Chef) run an agent on every server.
- **Idempotent:** running the same playbook twice gives the same result. A task that finds the machine already correct reports `ok`, not `changed`. A good playbook's second run reports `changed=0`.
- **Inventory:** the list of machines to configure. It can be a static file, or **dynamic**: asked from a cloud API at run time ("every running instance tagged `role=admin`").

The other words you'll meet: a **task** is one step (install a package, write a file); a **role** is a folder of related tasks with their defaults, templates and handlers; a **handler** is a task that runs only when notified, e.g. "restart sshd, but only if its config changed"; a **module** is the Python code behind each task (`dnf`, `user`, `template`, `get_url`…); a **collection** is a package of modules and plugins from Ansible Galaxy (here `amazon.aws`, `ansible.posix`, `community.general`, `community.docker`).

## Why big tech uses it

- **Not everything is a container.** Banks, telecoms and older systems run thousands of plain VMs; Ansible is the common way to keep them consistent.
- **Golden images:** many teams run Ansible inside **Packer** to bake a ready-made AMI, so new servers boot already configured instead of being configured after boot.
- **Network gear:** switches, routers and firewalls (Cisco, Juniper, Arista) are configured with Ansible over SSH, since they cannot run agents.
- **Day-2 operations:** patching, rotating keys, gathering facts across a fleet: one playbook, many hosts, in parallel.
- **Where it doesn't fit:** inside Kubernetes. A container image is already the server's configuration, and Kubernetes (with Helm and Argo CD here) keeps it running. Using Ansible to change running pods or managed nodes fights the platform: the next node replacement throws the change away.

## How it's wired here

```
Laptop ──make admin──► AWS API: "running instances tagged project=snapshot, role=admin?"
   │                         (amazon.aws.aws_ec2 dynamic inventory)
   └──SSH (from your IP only)──► Admin EC2 box (t3.micro, public subnet)
                                   ├─ kubectl / helm ──► EKS API (access entry for the box's IAM role)
                                   ├─ psql ────────────► RDS Postgres (private subnet, SG allows the box)
                                   └─ aws ─────────────► Secrets Manager (DB connection string)
```

**Terraform (`infra/env/admin.tf`)** builds the box with the rest of the session:

- `t3.micro` (free-tier eligible), Amazon Linux 2023 from AWS's public SSM parameter (never a stale AMI ID), IMDSv2 required, encrypted root disk deleted with the instance.
- The SSH rule allows only your current public IP (`/32`), looked up at plan time from `checkip.amazonaws.com` with the `hashicorp/http` provider, so it follows you between networks without extra arguments.
- Key pair `snapshot-admin` from `~/.ssh/id_ed25519.pub`. `verify-clean.sh` checks that no `snapshot-*` key pair is left after `make down`, since its fixed name would block the next `make up`.
- An IAM role (instance profile) with `eks:DescribeCluster` and read access to the two DB secrets, plus an **EKS access entry** granting `AmazonEKSClusterAdminPolicy`. No access keys ever land on the box.
- One extra rule on the RDS security group: port 5432 from the admin box's security group.

**Ansible (`ansible/`)**:

| File | What it does |
|---|---|
| `ansible.cfg` | inventory path, `remote_user = ec2-user`, a separate `~/.ssh/snapshot_known_hosts` (the box is rebuilt every session, so its host key changes) |
| `inventory/aws_ec2.yml` | dynamic inventory: region `ap-southeast-1`, filters `tag:project=snapshot`, `tag:role=admin`, running; connects by public IP; puts matches in group `admin` |
| `requirements.yml` | pinned collections |
| `site.yml` | one play on `admin`, with `become: true`, running 4 roles in order |
| `roles/base` | `git jq tmux tar postgresql17`, timezone, user `quang` with your key and passwordless sudo (sudoers file checked with `visudo -cf` before it's installed) |
| `roles/hardening` | sshd drop-in: no passwords, no root login, `MaxAuthTries 3`, `AllowUsers ec2-user quang`, checked with `sshd -t` before install, restart via handler; `dnf-automatic` applies security updates daily |
| `roles/tools` | `kubectl v1.37.4` and `helm v4.3.3` downloaded with **SHA-256 verification** against the publisher's checksum file; AWS CLI v2 |
| `roles/kubeconfig` | as `quang`: `aws eks update-kubeconfig` into a scratch file, copied over `~/.kube/config` only if different (so the second run stays `changed=0`), then `kubectl get --raw /readyz` as a smoke test. Tagged `aws` |

**`make admin`** (`scripts/admin.sh`) requires `AWS_PROFILE`, installs the pinned collections, asks the inventory for hosts and **stops with "no running admin box; run make up first"** if there are none (otherwise Ansible would happily "succeed" on zero hosts). It clears the box's IP from the known-hosts file, waits for port 22, then runs the playbook. It's separate from `make up`, so an Ansible problem can never break a session.

**Testing without AWS** (`scripts/test-ansible.sh`, also in CI as `.github/workflows/ansible.yml`): boots an Amazon Linux 2023 container with systemd and sshd (`ansible/tests/Dockerfile`), runs `site.yml` over the `community.docker.docker` connection with `--skip-tags aws`, runs it **again and fails unless `changed=0`**, then checks: password and root login off, the user and its sudo, the update timer, `psql`, `kubectl v1.37.4`, `helm v4.3.3`, AWS CLI v2, and that **both `quang` and `ec2-user` can still log in over SSH** (hardening must never lock you out). `scripts/admin_test.sh` checks the "no profile" and "no box" errors with fake Ansible commands.

Two lessons from building the test:

- `sshd -t -f /etc/ssh/sshd_config -o Include=<file>` is rejected (`Include` isn't allowed on the command line), so the drop-in is validated on its own with `sshd -t -f <file>`.
- On recent Ubuntu hosts, an **AppArmor profile for `unix_chkpwd`** also matches the copy inside a privileged container and blocks it from reading Amazon Linux's mode-`0000` `/etc/shadow`, which breaks PAM: `sudo` and SSH both fail with "Authentication service cannot retrieve authentication info". The kernel audit log (`apparmor="DENIED" … profile="unix-chkpwd"`) gave it away. The test image makes `/etc/shadow` owner-readable (`0400`); the real EC2 is unchanged.

## AWS proof

_Filled in after the AWS session._

## Interview talking points

- **Terraform vs Ansible?** "Terraform creates infrastructure through cloud APIs and tracks it in state; Ansible configures what runs inside servers over SSH and keeps no state: it checks the machine each time. Here Terraform builds the admin box, its firewall, IAM role and EKS access; Ansible hardens it and installs the tools."
- **What makes a playbook idempotent?** "Each task describes an end state, so modules only act on a difference. Raw `command` tasks aren't idempotent by nature, so I mark read-only ones `changed_when: false`, and for `aws eks update-kubeconfig`, which always rewrites its file, I generate a scratch copy and let `copy` decide whether anything changed. My CI runs the playbook twice and fails unless the second run reports `changed=0`."
- **Static or dynamic inventory?** "Dynamic. The box gets a new IP every session, so the inventory asks EC2 for running instances tagged `role=admin` instead of a hard-coded host list. That's how fleets work: autoscaling groups replace instances all the time."
- **How do you avoid locking yourself out while hardening SSH?** "Validate before install (`sshd -t`, `visudo -cf`), apply with a handler so sshd restarts only on a real change, keep `AllowUsers` covering both the bootstrap user and mine, and test the login over SSH after hardening, which my container test does."
- **How do you trust downloaded binaries?** "Pin the version and verify the publisher's SHA-256 (`get_url` `checksum:`), so a tampered or truncated file fails instead of landing in `/usr/local/bin`."
- **What would production do differently?** "No SSH port at all: **AWS Systems Manager Session Manager** with the `aws_ssm` connection plugin, IAM-controlled and fully logged. A **narrower EKS access policy** than cluster-admin, with full admin kept for break-glass. **Golden AMIs** baked with Packer + Ansible instead of configuring at boot. And **AWX / Ansible Automation Platform** to run playbooks centrally with audit logs instead of from a laptop."

## How to tear down

The box, its key pair, security group, IAM role, instance profile and EKS access entry are all in `infra/env`, so `make down` destroys them with everything else. `make verify-clean` checks for running EC2 instances tagged `project=snapshot`, `snapshot*` IAM roles and `snapshot-*` key pairs. On the laptop, `~/.ssh/snapshot_known_hosts` only holds old host keys and can be deleted any time; `uv tool uninstall ansible-core ansible-lint` removes Ansible.
