# Kubernetes Inventory Lab

A Go Inventory application runs in two Pods behind the `inventory` Kubernetes Service. One client Pod continuously requests `http://inventory:8080/inventory` and logs the responding Pod's name, UID, stock, and request counter. The stock is a fixed value of **10**; this lab demonstrates routing and Pod lifecycle rather than shared inventory storage.

## Architecture

```mermaid
flowchart TD
    C["Client Pod: Go HTTP client"] --> S["Service: inventory:8080"]
    S --> A["Inventory Pod A"]
    S --> B["Inventory Pod B"]
    K["Kubelet readiness checks: /readyz"] -.-> A
    K -.-> B
```

The Service selects Pods with `app: inventory`. Readiness controls which endpoints can receive normal Service traffic. The client opens a new TCP connection for every request so that repeated requests can reach different replicas; Kubernetes does not promise an alternating sequence or equal request counts.

## Deploy

Prerequisites: Docker, `kubectl`, a running local Kubernetes cluster, and PowerShell. Go 1.26 or newer is needed only for local tests; Docker builds the application without a host Go installation. All commands below run from the repository root in PowerShell.

### 1. Start a cluster and build the image

For **Docker Desktop Kubernetes**, enable Kubernetes in Docker Desktop settings and wait until it is running:

```powershell
kubectl config use-context docker-desktop
kubectl get nodes
docker build -t inventory-lab:v1 .
```

Alternatively, use **kind**:

```powershell
kind create cluster --name inventory-lab
docker build -t inventory-lab:v1 .
kind load docker-image inventory-lab:v1 --name inventory-lab
```

Or **minikube**:

```powershell
minikube start
minikube image build -t inventory-lab:v1 .
```

Check `kubectl config current-context` before deploying. For Docker Desktop, the image must be available to its Kubernetes image store; if a Pod reports `ErrImagePull` or `ImagePullBackOff` despite the successful local build, use the kind image-loading workflow above or make the image available to the selected cluster. An unreachable API endpoint means the cluster must be started or the context corrected first.

### 2. Deploy two Inventory replicas and one client

```powershell
kubectl apply -f k8s/lab.yaml
kubectl rollout status -n inventory-lab deployment/inventory --timeout=120s
kubectl rollout status -n inventory-lab deployment/inventory-client --timeout=120s
kubectl get pods -n inventory-lab -o wide
kubectl get service inventory -n inventory-lab
```

Expect two Inventory Pods and one client Pod, each `1/1 Running`. The Service is internal (`ClusterIP`), so requests originate inside the client Pod rather than from a host browser.

To watch the existing client's continuous traffic in a second terminal:

```powershell
kubectl logs -n inventory-lab deployment/inventory-client --tail=12 --follow
```

The client logs every request and continues sending requests after transient failures.

## Evidence and results

### Deployment and service discovery

The deployment ran two Inventory replicas and one client Pod, all `1/1 Running`. The client used `http://inventory:8080/inventory` rather than individual Pod addresses.

![Two Inventory replicas, one client, and the inventory Service](evidence/screenshots/01-deployment.png)

All 30 sampled requests succeeded: `inventory-585cd74c7f-4j6pv` served 13 and `inventory-585cd74c7f-tx8zw` served 17. The helper samples traffic inside the existing client Pod and groups responses by replica.

![Service-name requests served by both replicas](evidence/screenshots/02-both-replicas.png)

### Readiness failure

Pod `inventory-585cd74c7f-4j6pv` became `0/1 Running`, with zero restarts and endpoint readiness `False`. The other replica remained ready.

![Unready Pod remains running with endpoint readiness False](evidence/screenshots/03-readiness-failure.png)

All 30 requests in the failure sample succeeded through the Service and reached only `inventory-585cd74c7f-tx8zw`.

![Only the ready replica serves sampled Service traffic](evidence/screenshots/03-readiness-failure-traffic.png)

The readiness toggle creates `/state/unready` in the selected Pod's `emptyDir` volume. `/readyz` returns `503` while `/livez` and `/inventory` remain available. Kubernetes readiness routing excludes the Pod from normal Service traffic; the application does not reject Inventory requests itself, and the independent liveness probe does not restart the container.

### Readiness recovery

After readiness was restored, both original Pods were `1/1 Running` with zero restarts and endpoint readiness `True`.

![Both original Pods and endpoints ready again](evidence/screenshots/04-readiness-recovery.png)

The recovery sample succeeded for all 30 requests: the restored Pod served 18 and the other replica served 12.

![Service requests reach both original Pods after readiness recovery](evidence/screenshots/04-readiness-recovery-traffic.png)

### Pod deletion and replacement

Deleting `inventory-585cd74c7f-4j6pv` caused the Deployment's ReplicaSet to create `inventory-585cd74c7f-jgjhb`. The watch records the new Pod progressing from Pending through ContainerCreating to Running and ready. Client logs show successful Service-name requests reaching the surviving and replacement replicas.

![Pod deletion, replacement activity, and ongoing Service-name client traffic](evidence/screenshots/05-pod-deletion.png)

The replacement had a different name and UID. Both current Inventory Pods were ready, while the Service name, UID, and ClusterIP remained unchanged.

![Different replacement Pod identity and unchanged Service](evidence/screenshots/06-pod-replacement.png)

The final sample succeeded for all 30 requests: the replacement served 16 and the surviving replica served 14. The client continued using the same Service URL.

![Service requests reach both current replicas including the replacement](evidence/screenshots/06-pod-replacement-traffic.png)

These samples demonstrate successful routing and recovery during the recorded run. A connection already in flight can still fail during deletion; the continuous client records errors and continues with later requests.

## Reproduce the checks

The traffic helper samples 30 requests and optionally checks the exact set of responding replicas. Service selection is probabilistic and does not guarantee equal counts.

```powershell
$podNames = @((kubectl get pods -n inventory-lab -l app=inventory -o json | ConvertFrom-Json).items.metadata.name)
./scripts/Sample-Traffic.ps1 -ExpectedPods $podNames
```

Readiness is controlled per Pod. Routing converges asynchronously after the next readiness probe.

```powershell
$target = $podNames[0]
kubectl exec -n inventory-lab $target -- /lab ready -value=false
kubectl wait -n inventory-lab --for=condition=Ready=false pod/$target --timeout=60s
```

Restore readiness:

```powershell
kubectl exec -n inventory-lab $target -- /lab ready -value=true
kubectl wait -n inventory-lab --for=condition=Ready pod/$target --timeout=60s
```

Pod replacement can be observed with the watch running in one terminal and deletion issued in another:

```powershell
kubectl get pods -n inventory-lab -l app=inventory --watch --output-watch-events
```

```powershell
kubectl delete pod -n inventory-lab $target
kubectl rollout status -n inventory-lab deployment/inventory --timeout=120s
```

## Reflection

A stable Service name lets the client reach Inventory without tracking individual Pod names or IP addresses. When a Pod fails or is replaced, Kubernetes updates the Service's endpoints while the client keeps using the same URL. Readiness checks help route new connections to Pods that can currently serve requests. This reduces client configuration changes and lets replicas recover independently, although requests already in flight may still need retries.

## Local verification

```powershell
go test ./...
go vet ./...
```

These in-process checks cover the readiness toggle, continued application availability while unready, response identity, the client's Service-name URL, and continued requests after an error. The screenshots above document Kubernetes routing and replacement in a live Docker Desktop cluster.

## Cleanup

```powershell
kubectl delete namespace inventory-lab
```

## References

- [Kubernetes: Liveness, readiness, and startup probes](https://kubernetes.io/docs/concepts/workloads/pods/probes/)
- [Kubernetes: Services](https://kubernetes.io/docs/concepts/services-networking/service/)
