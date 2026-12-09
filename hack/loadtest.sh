#!/usr/bin/env bash
# Load test ArguTUI on a real Argo CD (run hack/kind-argocd.sh first).
#
# Creates:
#   - "loadtest-big": one application with BIG_CONFIGMAPS ConfigMaps and
#     BIG_DEPLOYMENTS x BIG_REPLICAS pods (thousands of tree nodes);
#   - ApplicationSet "loadtest": APPS small applications (many-apps list).
#
#   APPS=300 BIG_CONFIGMAPS=5000 hack/loadtest.sh          # create / update
#   hack/loadtest.sh delete                                 # remove everything
#
# The chart is pulled from GitHub (hack/loadtest/chart on REVISION).
set -euo pipefail
APPS=${APPS:-200}
BIG_CONFIGMAPS=${BIG_CONFIGMAPS:-3000}
BIG_DEPLOYMENTS=${BIG_DEPLOYMENTS:-20}
BIG_REPLICAS=${BIG_REPLICAS:-5}
SMALL_CONFIGMAPS=${SMALL_CONFIGMAPS:-10}
REPO=${REPO:-https://github.com/Jack200062/ArguTUI.git}
REVISION=${REVISION:-main}

if [ "${1:-}" = delete ]; then
  kubectl -n argocd delete applicationset loadtest --ignore-not-found
  kubectl -n argocd delete application loadtest-big --ignore-not-found
  echo "Deleting applications cascades to their namespaces' resources; namespaces loadtest-* can be removed with:"
  echo "  kubectl get ns -o name | grep loadtest- | xargs kubectl delete"
  exit 0
fi

kubectl apply -f - <<YAML
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata:
  name: loadtest-big
  namespace: argocd
  finalizers: [resources-finalizer.argocd.argoproj.io]
spec:
  project: default
  source:
    repoURL: ${REPO}
    targetRevision: ${REVISION}
    path: hack/loadtest/chart
    helm:
      parameters:
        - {name: configMaps, value: "${BIG_CONFIGMAPS}"}
        - {name: deployments, value: "${BIG_DEPLOYMENTS}"}
        - {name: replicas, value: "${BIG_REPLICAS}"}
  destination:
    server: https://kubernetes.default.svc
    namespace: loadtest-big
  syncPolicy:
    automated: {prune: true}
    syncOptions: [CreateNamespace=true, ServerSideApply=true]
YAML

elements=""
for i in $(seq -w 1 "$APPS"); do
  team=$(( 10#$i % 8 ))
  elements+="        - {name: \"svc-${i}\", team: \"team-${team}\"}"$'\n'
done

kubectl apply -f - <<YAML
apiVersion: argoproj.io/v1alpha1
kind: ApplicationSet
metadata:
  name: loadtest
  namespace: argocd
spec:
  goTemplate: true
  generators:
    - list:
        elements:
${elements}
  template:
    metadata:
      name: 'lt-{{.name}}'
      labels: {team: '{{.team}}', loadtest: "true"}
      finalizers: [resources-finalizer.argocd.argoproj.io]
    spec:
      project: default
      source:
        repoURL: ${REPO}
        targetRevision: ${REVISION}
        path: hack/loadtest/chart
        helm:
          parameters:
            - {name: configMaps, value: "${SMALL_CONFIGMAPS}"}
            - {name: deployments, value: "1"}
            - {name: replicas, value: "0"}
      destination:
        server: https://kubernetes.default.svc
        namespace: 'loadtest-{{.name}}'
      syncPolicy:
        automated: {prune: true}
        syncOptions: [CreateNamespace=true]
YAML

cat <<MSG
Created loadtest-big (${BIG_CONFIGMAPS} ConfigMaps, ${BIG_DEPLOYMENTS}x${BIG_REPLICAS} pods) and ${APPS} applications.
Argo CD needs a few minutes to sync everything. Then in ArguTUI try:
  /lt-svc            filter the generated apps        :res loadtest-big   open the big tree
  /label:loadtest    label filter                     E / C / t            expand, collapse, flat mode
  space + s          bulk sync                        /kind:pod            filter the tree
For 10k+ applications use the fake API server instead (no cluster needed):
  go run ./cmd/fakeargocd -apps 10000 -big 50000 &
  ARGOCD_SERVER=http://127.0.0.1:8088 argutui -c env
MSG
