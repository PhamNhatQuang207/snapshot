#!/usr/bin/env bash
# Bring up a whole study session: infrastructure, app, website, demo data.
set -euo pipefail
cd "$(dirname "$0")/.."
start=$SECONDS
region=ap-southeast-1

echo "==> 1/6 build thumbnail Lambda & terraform apply (network, EKS, RDS, ElastiCache Redis, SNS/SQS, S3/Lambda, DynamoDB, add-ons, ALB, CloudFront, Argo CD) ~20 min"
scripts/build-thumbnail-lambda.sh >/dev/null
terraform -chdir=infra/env init -input=false >/dev/null
terraform -chdir=infra/env apply -auto-approve -input=false
domain="$(terraform -chdir=infra/env output -raw cloudfront_domain)"

echo "==> 2/6 kubeconfig"
aws eks update-kubeconfig --name snapshot --region "$region" >/dev/null
# GUI apps (Headlamp) don't get the shell's PATH, so point kubeconfig at the absolute aws binary.
# (kubectl config set can't address exec fields, so edit the file with yq; args stay intact.)
user="$(kubectl config view --minify -o jsonpath='{.users[0].name}')"
kubeconfig="${KUBECONFIG:-$HOME/.kube/config}"
kubeconfig="${kubeconfig%%:*}"
U="$user" B="$(command -v aws)" yq -i '(.users[] | select(.name == strenv(U)) | .user.exec.command) = strenv(B)' "$kubeconfig"

echo "==> 3/6 waiting for Argo CD to deploy services (max 10 min)"
for app in post-service user-service feed-service notification-service; do
  kubectl -n argocd wait "application/$app" --for=jsonpath='{.status.health.status}'=Healthy --timeout=10m >/dev/null
done

echo "==> 4/6 waiting for the API through CloudFront"
api_up=0
for _ in $(seq 1 60); do
  posts_code="$(curl -s --max-time 10 -o /dev/null -w '%{http_code}' "https://$domain/api/posts" || true)"
  users_code="$(curl -s --max-time 10 -o /dev/null -w '%{http_code}' "https://$domain/api/users" || true)"
  # Feed, inbox, and upload-url need a login: 401 without a token proves the service is up and checking tokens.
  feed_code="$(curl -s --max-time 10 -o /dev/null -w '%{http_code}' "https://$domain/api/feed" || true)"
  notif_code="$(curl -s --max-time 10 -o /dev/null -w '%{http_code}' "https://$domain/api/notifications" || true)"
  upload_code="$(curl -s --max-time 10 -o /dev/null -w '%{http_code}' -X POST "https://$domain/api/posts/upload-url" || true)"
  if [ "$posts_code" = 200 ] && [ "$users_code" = 200 ] && [ "$feed_code" = 401 ] && [ "$notif_code" = 401 ] && [ "$upload_code" = 401 ]; then
    api_up=1
    break
  fi
  sleep 5
done
if [ "$api_up" -ne 1 ]; then
  echo "API not answering at https://$domain/api/* after 5 min; check: kubectl -n snapshot get pods" >&2
  exit 1
fi

echo "==> 5/6 website (build, upload to S3, invalidate CloudFront)"
if [ -s "$HOME/.nvm/nvm.sh" ]; then # use the Node version pinned in frontend/.nvmrc
  set +u
  # shellcheck disable=SC1091
  source "$HOME/.nvm/nvm.sh"
  nvm use "$(cat frontend/.nvmrc)" >/dev/null
  set -u
fi
scripts/deploy-frontend.sh >/dev/null

echo "==> 6/6 demo data"
# Always run: the seed only creates what's missing, and always rechecks the feed and inbox.
scripts/seed.sh "https://$domain"

elapsed=$((SECONDS - start))
echo "Snapshot is up: https://$domain  (took $((elapsed / 60))m$((elapsed % 60))s)"
echo "Demo logins: alice and bob; password: terraform -chdir=infra/env output -raw demo_password"
echo "Grafana: kubectl -n monitoring port-forward svc/kube-prometheus-stack-grafana 3000:80  -> http://localhost:3000"
echo "         user admin; password: terraform -chdir=infra/env output -raw grafana_password"
