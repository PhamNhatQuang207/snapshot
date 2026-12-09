# Milestone 7: Ansible Admin Box and Project Wrap-up: design

Date: 2026-12-09. Status: draft for owner approval.
Parent spec (binding): `2026-10-26-devops-learning-platform-design.md` §6 ("Ansible configures the admin EC2 box: users and SSH keys, OS hardening, installs kubectl/helm/awscli/psql, configures kubeconfig. Runs from the owner's laptop.") and §7 Phase 9 (Ansible) and Phase 11 (Wrap-up).
This is the **last milestone**. After it, the project is finished.

## 1. Intent

Snapshot runs entirely on containers, so it has no natural job for Ansible. The parent spec gives Ansible its real-world job instead: configuring a **plain server**. This milestone adds one small EC2 "admin box" (a bastion) in a public subnet. Ansible, run from the owner's laptop, turns it into a hardened machine from which the owner can run `kubectl`/`helm` against EKS and `psql` into the private RDS database.

Ansible configures only the admin box. It does not touch the EKS control plane (AWS runs it, so there is nothing to SSH into) or the worker nodes (managed node group, built from an AWS image and replaced often).

Then the project closes with the spec's Phase 11 wrap-up: everything built and learned is written down so the owner can explain it in interviews and pick it up again later.

**Owner's definition of "end the project" (2026-12-09):** all the knowledge and work is finished and recorded. The kept bootstrap layer (S3 state bucket, ECR repos and images, GitHub CI role) stays. The README reminds the owner to delete it before the Free-plan credits expire (2027-02-17).

## 2. Decisions made with the owner

| # | Decision | Choice |
|---|---|---|
| D1 | End state of the AWS account | Keep the bootstrap layer. Add a README reminder with exact cleanup steps for before 2027-02-17. |
| D2 | Where the box lives / how Ansible reaches it | **Approach A**: box inside `infra/env` (created by `make up`, destroyed by `make down`), Ansible over SSH, hosts found by AWS tag (dynamic inventory). |

## 3. Approaches considered

- **A. Box in `infra/env`, Ansible over SSH with the `amazon.aws.aws_ec2` dynamic inventory (chosen).** The box shares the session lifecycle, so nothing new to create or destroy. It is also the textbook Ansible model (agentless, SSH, inventory by tags) that interviews ask about.
- **B. Box in its own Terraform layer `infra/admin`.** Optional per session, but one more apply/destroy step, and it must read the env layer's VPC and cluster outputs through remote state. More parts, no extra learning. Dropped.
- **C. Like A, but Ansible connects through AWS Systems Manager (no SSH port open).** More secure and common in production, but it hides the plain SSH model and needs an extra connection plugin plus an S3 bucket for file transfer. Covered in the learning note as "how production would differ". Dropped.

## 4. Goals

### 4.1 Admin box (`infra/env/admin.tf`)

- `aws_instance` **`t3.micro`** (free-tier eligible) in the first public subnet, Amazon Linux 2023 AMI looked up via the public SSM parameter (`/aws/service/ami-amazon-linux-latest/al2023-ami-kernel-default-x86_64`), public IPv4, IMDSv2 required, encrypted root volume deleted on termination. Tags: `Name = snapshot-admin`, `role = admin` (plus the provider's `project = snapshot`).
- `aws_key_pair` from the owner's laptop public key, `~/.ssh/id_ed25519.pub` (variable with that default path).
- Security group: **SSH (22) only from the owner's current public IP /32**, found at apply time with the `hashicorp/http` provider (`https://checkip.amazonaws.com`). So nothing extra has to be passed to `make up` or `make down`. Egress open (packages, EKS API, AWS APIs).
- One new ingress rule on the RDS security group: **5432 from the admin box security group**. Redis is not opened (the spec only asks for `psql`).
- IAM role + instance profile for the box:
  - `eks:DescribeCluster` on the cluster (for `aws eks update-kubeconfig`).
  - `secretsmanager:GetSecretValue` on the two DB secrets (so the owner can fetch the DB connection string on the box instead of copying it).
- EKS access entry for the role with `AmazonEKSClusterAdminPolicy` (it is the admin box, so it gets admin rights). The learning note says production would scope this down.
- Output `admin_public_ip`.
- `verify-clean.sh` already checks for running EC2 instances tagged `project=snapshot`. It gains a check for leftover key pairs named `snapshot-*`.

### 4.2 Ansible (`ansible/`)

```
ansible/
  ansible.cfg              inventory path, remote_user=ec2-user, SSH accept-new host keys
  requirements.yml         pinned collections (amazon.aws, ansible.posix, community.general as needed)
  inventory/aws_ec2.yml    dynamic inventory: region ap-southeast-1, tag project=snapshot, role=admin, running only, connect by public IP, group "admin"
  site.yml                 hosts: admin; roles in order below
  roles/
    base/        packages (git, jq, tmux, postgresql client), timezone, an admin user with the laptop's SSH key and passwordless sudo (sudoers drop-in, validated with visudo)
    hardening/   sshd drop-in (no passwords, no root login, MaxAuthTries 3, AllowUsers) validated with `sshd -t`, restart handler; automatic security updates (dnf-automatic timer)
    tools/       kubectl and helm at pinned versions with checksum-verified downloads; assert AWS CLI v2 is present (it ships with AL2023)
    kubeconfig/  as the admin user: `aws eks update-kubeconfig --name snapshot` (idempotent: only reports "changed" when the file changes). Tagged `aws`
```

- **Idempotent:** a second `ansible-playbook` run must report `changed=0`. This is tested (4.3).
- **Entry point:** `make admin`. It installs the pinned collections, then runs the playbook with `AWS_PROFILE` from the environment. It stays separate from `make up` so the main session does not depend on Ansible.
- **Laptop install:** `pipx install ansible-core` plus `pipx inject` of `boto3`/`botocore` (needed by the dynamic inventory) and `ansible-lint`. Documented in the README.

### 4.3 Free local test (no AWS)

- `ansible/tests/Dockerfile`: Amazon Linux 2023 + systemd + openssh-server, booted with `/sbin/init`, so sshd and timers behave like a real EC2.
- `scripts/test-ansible.sh`: build and start the container, run `site.yml` against it over the `community.docker.docker` connection with `--skip-tags aws`, run it **again and fail unless `changed=0`**, then check the result: `kubectl version --client`, `helm version`, `psql --version`, and `sshd -T` showing `passwordauthentication no` and `permitrootlogin no`. Remove the container at the end.
- `ansible-lint` passes on the whole `ansible/` tree.
- CI: new `.github/workflows/ansible.yml`, path-filtered on `ansible/**`, that runs `ansible-lint` and `scripts/test-ansible.sh`. No AWS credentials.

### 4.4 AWS proof (one session; ask the owner before `make up` and `make down`)

`make up` → `make admin` (expect a converged run, then a second run with `changed=0`) → SSH in as the admin user → `kubectl get nodes`, `kubectl -n snapshot get pods`, `helm list -A`, `psql` into RDS with the connection string from Secrets Manager → check that password SSH is refused → `make down` → `make verify-clean`. Record the results in learning note 20.

### 4.5 Wrap-up (spec Phase 11)

- `docs/learn/20-ansible.md`: the standard five headings, plus Terraform vs Ansible, agentless/SSH/idempotency/inventory, where Ansible fits in container-heavy companies (plain servers, golden images with Packer, network gear) and where it doesn't, and the AWS proof results.
- `docs/learn/21-how-prod-would-differ.md`: one place collecting the lab trade-offs already spread across notes 01–20 (no domain/ACM, public EKS endpoint, single NAT, spot only, no RDS backups or Multi-AZ, ephemeral Loki/Tempo, SSH bastion vs SSM, cluster-admin box, checkov soft-fail…), each with what production would do instead.
- `docs/learn/22-career-roadmap.md`: what this project covered, mapped to DevOps/platform job skills, what to learn next, and certifications worth considering.
- `docs/learn/00-overview.md`: complete notes index (00–22) and final project status.
- **README:** final status ("all milestones complete"), a 10–15 minute **demo walkthrough script** (what to run and say, in order, from `make up` to `make down`), a `make admin` / Ansible section, and a **"Before the free credits end (2027-02-17)" cleanup reminder** with the exact steps to delete the bootstrap layer (empty and delete the ECR repos and the versioned state bucket, then `terraform destroy` in `infra/bootstrap`, then disable/delete the GitHub Actions workflows or repo secrets that would start failing).
- **Diagram:** redraw the Archify AWS overview (`.archify/architecture-snapshot-*`, English + Vietnamese) to the final architecture, including the admin box, and update `.archify/index.html` and README links. The delivery-flow diagram is updated only if it no longer matches the pipeline.
- `CLAUDE.md`: mark Milestone 7 complete and the project finished, and add the Ansible commands to the table.

## 5. Non-goals

- Ansible configuring EKS nodes, the control plane or anything inside Kubernetes.
- Packer/golden images, SSM Session Manager, AWX/Ansible Tower: explained in notes, not built.
- Redis access from the box.
- Deleting the bootstrap layer (owner decision D1).

## 6. Anti-goals (failure even if it "works")

- SSH open to `0.0.0.0/0`, or password login left on.
- A playbook that reports changes on every run (not idempotent).
- Any secret (DB password, private key, Terraform state/plan) committed to the public repo.
- A resource that survives `make down` or collides on the next `make up` (e.g. a fixed-name key pair left behind).

## 7. Constraints

- AWS Free plan: only free-tier-eligible instance types (`t3.micro` is). Public IPv4 costs ~$0.005/h, which is acceptable.
- Ask before `make up`, `make down`, push and PR. Never commit plan/state files.
- Branch `milestone-7`, PR into `main`.

## 8. Left to the builder

Exact pinned versions (ansible-core, collections, kubectl matching EKS 1.37, helm), the AL2023 Postgres client package name, the admin user's name, and the role internals, as long as the goals and anti-goals hold.
