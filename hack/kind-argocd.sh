#!/usr/bin/env bash
# Creates a local kind cluster with Argo CD and a sample application, then
# prints the commands to run ArguTUI and the integration tests against it.
# Requirements: docker, kind, kubectl.
set -euo pipefail
CLUSTER=${CLUSTER:-argutui}
ARGOCD_VERSION=${ARGOCD_VERSION:-v2.14.3}
PORT=${PORT:-8080}

kind get clusters | grep -qx "$CLUSTER" || kind create cluster --name "$CLUSTER" --wait 120s
kubectl create namespace argocd --dry-run=client -o yaml | kubectl apply -f -
kubectl apply -n argocd --server-side -f "https://raw.githubusercontent.com/argoproj/argo-cd/${ARGOCD_VERSION}/manifests/install.yaml"
kubectl -n argocd rollout status deploy/argocd-server --timeout=600s
kubectl -n argocd rollout status deploy/argocd-repo-server --timeout=600s

kubectl apply -f - <<'YAML'
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata:
  name: guestbook
  namespace: argocd
spec:
  project: default
  source:
    repoURL: https://github.com/argoproj/argocd-example-apps.git
    path: guestbook
    targetRevision: HEAD
  destination:
    server: https://kubernetes.default.svc
    namespace: guestbook
  syncPolicy:
    syncOptions: [CreateNamespace=true]
YAML

PASSWORD=$(kubectl -n argocd get secret argocd-initial-admin-secret -o jsonpath='{.data.password}' | base64 -d)
kubectl -n argocd port-forward svc/argocd-server "${PORT}:443" >/dev/null 2>&1 &
sleep 3
cat <<MSG
Argo CD is available on https://localhost:${PORT} (admin / ${PASSWORD})

Run ArguTUI:
  cat > /tmp/argutui.yml <<CFG
  instances:
    - name: kind
      url: https://localhost:${PORT}
      loginType: credentials
      username: admin
      insecureSkipVerify: true
  CFG
  argutui --config /tmp/argutui.yml

Integration tests:
  ARGUTUI_IT_SERVER=https://localhost:${PORT} ARGUTUI_IT_PASSWORD='${PASSWORD}' ARGUTUI_IT_SYNC_APP=guestbook \\
    go test -tags integration ./internal/argocd -run Integration -v
MSG
