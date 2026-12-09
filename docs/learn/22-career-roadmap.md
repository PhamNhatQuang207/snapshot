# 22. Career Roadmap: What This Project Covered and What Comes Next

## What it is

A map from Snapshot to DevOps / platform / cloud engineering jobs: which skills job postings ask for that this project now proves, which ones it doesn't cover yet, and a suggested order for learning the rest, with certifications where they help.

## Why big tech uses it

Hiring loops for DevOps and platform roles test a predictable set of areas: infrastructure as code, Kubernetes, CI/CD, cloud networking and IAM, observability, incident thinking and cost awareness. A fullstack engineer moving into DevOps already has the coding and debugging. The gap is usually operations and infrastructure depth, and that gap is what this project targeted.

## How it's wired here

### Skills this project proves (with where to point an interviewer)

| Job requirement | What you built | Notes |
|---|---|---|
| Infrastructure as code (Terraform) | two-layer design (kept bootstrap + disposable env), S3 state with native locking, pinned modules, ~165 resources created and destroyed per session | 02, 03, 09 |
| AWS networking & IAM | VPC with public/private subnets and NAT, security groups by reference, GitHub OIDC (no CI keys), EKS Pod Identity per service, IMDSv2, least-privilege policies | 03, 07, 14, 20 |
| Kubernetes | EKS, shared Helm chart, probes, graceful shutdown, HPA, PDB, headless gRPC services, External Secrets, LB controller | 03, 04, 06, 12, 19 |
| GitOps & CI/CD | Argo CD app-of-apps, path-filtered GitHub Actions, Trivy scans, image tag bumps committed to Git, buf breaking-change checks | 06, 07, 10 |
| Distributed systems | gRPC contracts, Redis fan-out, SNS/SQS with DLQs, transactional outbox, idempotent consumers, S3 → Lambda pipeline | 10–15, 17 |
| Security | Cognito OIDC + PKCE, JWT/JWKS verification, presigned uploads, CloudFront OAC, SSH hardening, checksum-verified binaries | 05, 16, 17, 20 |
| Observability | OpenTelemetry traces/logs/metrics, trace context across async hops, Prometheus, Loki, Tempo, Grafana, CloudWatch, an alert with promtool tests | 18 |
| Reliability | load tests with k6, zero-downtime pod kills, poison-message drills, teardown verification | 09, 19 |
| Configuration management | Ansible roles, dynamic inventory, idempotency tested in CI | 20 |
| Cost awareness | Free-plan constraints, spot, single NAT, nightly teardown, `verify-clean` | 08, 09, 21 |

### Gaps worth closing next (in this order)

1. **Linux and networking fundamentals, deeper.** systemd, processes and signals, file permissions, DNS, TCP, TLS handshakes, `tcpdump`/`ss`/`dig`. Every incident ends up here. (The AppArmor/PAM bug in note 20 is a good example of this kind of debugging.)
2. **Kubernetes operations.** Upgrades, node drains, resource requests and limits tuning, NetworkPolicies, RBAC design, and debugging `CrashLoopBackOff` / `OOMKilled` / DNS failures. Then Karpenter and cluster upgrades on EKS.
3. **Incident response and SRE practice.** SLOs and error budgets, on-call, alert design (symptoms, not causes), runbooks, blameless postmortems. Read Google's *Site Reliability Engineering* and *The Site Reliability Workbook* (both free online).
4. **Security in depth.** Policy as code (OPA Gatekeeper / Kyverno), image signing (cosign / Sigstore), SBOMs, secrets rotation, AWS Organizations with SCPs (on a paid account), IAM Access Analyzer.
5. **Service mesh and progressive delivery.** Istio or Linkerd for mTLS and traffic splitting; Argo Rollouts for canary releases driven by metrics.
6. **Multi-account AWS and platform engineering.** Landing zones, account vending, internal developer platforms (Backstage), golden paths, Terraform modules published for other teams.
7. **FinOps.** Cost allocation tags, Savings Plans and Reserved Instances, rightsizing, Kubecost.
8. **A second cloud or a scripting language for ops.** Basic GCP or Azure equivalents, and Python for automation (boto3, small CLIs).

### Certifications worth considering (suggested order)

| Certification | Why | When |
|---|---|---|
| **HashiCorp Terraform Associate** | quick win: you already use everything on the exam | first, 1–2 weeks of review |
| **AWS Certified Solutions Architect – Associate (SAA-C03 or its successor)** | the most requested AWS cert; formalizes VPC, IAM, storage and HA trade-offs you met here | second |
| **CKA (Certified Kubernetes Administrator)** | hands-on, performance-based exam; proves you can operate clusters, not just deploy to them | third; practise on killer.sh |
| **AWS Certified DevOps Engineer – Professional** | CI/CD, monitoring and automation on AWS at depth | after SAA and some work experience |
| **CKS (Certified Kubernetes Security Specialist)** | Kubernetes security; requires CKA | optional, for security-leaning roles |

Certifications open doors in screening. This repository is what holds up in the technical interview: walk through it (README "Demo walkthrough") and explain the trade-offs in note 21.

### Turning the project into interview material

- **A 2-minute pitch:** "I built a mini Instagram as four Go microservices on EKS, fully in Terraform, deployed by Argo CD from GitHub Actions, with event-driven fan-out on SNS/SQS, Cognito auth, S3 uploads with a Lambda, full OpenTelemetry observability, autoscaling and resilience drills, and an Ansible-managed bastion. I tore it down after every session, so the whole thing cost credits only while I used it."
- **Three stories to prepare** (situation, what you did, result): the Free-plan instance-type refusal and the EKS probe (note 00); the LB-controller webhook install-order failure (note 04); the HPA vs Argo CD replica fight (note 19), or the AppArmor/PAM test failure (note 20).
- **Keep it alive:** pin the repo on your GitHub profile, keep the diagrams in `.archify/` current, and add a short demo video recorded during one `make up` session.

## Interview talking points

- "This project gave me a working end-to-end platform. What I'm going deeper on now is Kubernetes operations (CKA), SRE practice like SLOs and incident response, and security policy as code."
- "I can explain every layer of my stack from the browser to the database, and every shortcut I took, with what I'd do in production."

## How to tear down

Nothing to tear down. The AWS resources that still exist after the project (the bootstrap layer) are covered by the README section "Before the free credits end (2027-02-17)".
