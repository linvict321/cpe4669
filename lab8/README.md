# Lab 8 - Distributed Word Count With Docker & Kubernetes

## Startup Docker Engine

Note that if you installed Docker Engine/Desktop on Windows rather than directly inside WSL Ubuntu, follow these instructions before proceeding:

```
Open Docker Desktop from the Windows Start menu. Check:
- Settings → General → Use WSL 2 based engine is enabled, if shown.
- Settings → Resources → WSL Integration has their Ubuntu distribution enabled.
- Click Apply / Apply & Restart if changes are pending.
If WSL Integration is missing, use Docker’s system tray menu to Switch to Linux containers, if offered. These settings follow
```

Make sure the docker socket is active (commands for in WSL Ubuntu)

```bash
sudo systemctl start docker.socket docker.service
sudo systemctl status docker
```

If that fails with “permission denied”, fix your user’s Docker group access:

```bash
sudo usermod -aG docker "$USER"
newgrp docker
```

To turn off the Docker Engine and its socket entirely when finished:

```bash
sudo systemctl stop docker.service docker.socket
```

## Kubernetes

kubectl can be installed according to the kubernetes docs for cli cluster management. I used apt for WSL Ubuntu 22.04 (see [Install using native package management](https://kubernetes.io/docs/tasks/tools/install-kubectl-linux/))

Kind is used for local kubernetes environment management, which I installed via go within my WSL terminal (make sure go is installed first):

```bash
go install sigs.k8s.io/kind@v0.33.0
```

### Cluster Setup

1. To then use Kind to locally host the word counter app, a cluster is first created.

```bash
kind create cluster --name lab8
```

2. Verify the cluster is running. You should see `lab8-control-plane` with status `Ready`

```bash
kubectl --context kind-lab8 get nodes
```

3. Then build the application images. Note we don't build redis since that's pulled from dockerhub(?)

```bash
docker build -t lab8-frontend:latest ./frontend
docker build -t lab8-worker:latest ./worker
```

4. The frontend and worker custom Docker images must be loaded from your host Docker Engine into the Kind cluster's node(s).

```bash
kind load docker-image lab8-frontend:latest lab8-worker:latest --name lab8
```

5. Deploy the Redis pod first. Necessary since the worker(s) immediately connect to Redis when starting, so this avoids a worker startup failure (if Redis were unavailable).

```bash
kubectl --context kind-lab8 apply -f k8s/redis.yaml
kubectl --context kind-lab8 rollout status deployment/redis --timeout=120s
```

6. Deploy the frontend and worker pods

```bash
kubectl --context kind-lab8 apply -f k8s/frontend.yaml
kubectl --context kind-lab8 apply -f k8s/worker.yaml

kubectl --context kind-lab8 rollout status deployment/frontend --timeout=120s
kubectl --context kind-lab8 rollout status deployment/worker --timeout=120s
```

Verify everything is running in the cluster correctly.

```bash
kubectl --context kind-lab8 get pods,services,pvc,pv
```

The following pods should output if everything was successful.

```
frontend-...   1/1   Running
redis-...      1/1   Running
worker-...     1/1   Running
worker-...     1/1   Running
```

7. Open the frontend

```bash
kubectl --context kind-lab8 port-forward service/frontend 5000:5000
```

Now you can open `http://localhost:5000/` in a browser and use the application.

To query the persistently stored contents after sending a word count reqest, use:

```bash
kubectl --context kind-lab8 exec deployment/redis -- \
  redis-cli GET "result:<request-id>"
```

Note that this persistent storage does not survive deleting the pod cluster.

### Troubleshooting

If a pod fails, inspect it with

```bash
kubectl --context kind-lab8 describe pod <pod-name>
kubectl --context kind-lab8 logs <pod-name>
```

### Cluster Teardown

To tear down the cluster, its node containers, and everything deployed within (frontend, workers, redis) when finished:

```bash
kind delete cluster --name lab8
```

Then ctcl+c the terminal running kubectl port-forward. Verify the cluster is closed using

```bash
kind get clusters
```

## Failure Detection and Recovery (Part 6)

Simulate a pod failure by manually deleting one pod using, then watch Kind automatically create a new pod to replace it.

```bash
kubectl --context kind-lab8 delete pod <pod-name>
```

### Rolling Out Updates (Part 8)

A dummy frontend v2 version exists in `frontend/templates/index_v2.html`. To demonstrate rolling out an update, make the following (temporary) changes.

1. Update the `/` route in `frontend/app.py` to `return render_template("index_v2.html")`
2. Build a new frontend image tagged `v2` and load into Kind

```bash
docker build -t lab8-frontend:v2 ./frontend
kind load docker-image lab8-frontend:v2 --name lab8
```

3. Within `k8s/frontend.yaml`, change the `Deployment` portion's `container` `image` from `lab8-frontend:latest` to `lab8-frontend:v2`
4. Now apply the rollout. Kind will create a new frontend pod and replace the old one.

```bash
kubectl --context kind-lab8 apply -f k8s/frontend.yaml
kubectl --context kind-lab8 rollout status deployment/frontend --timeout=120s
kubectl --context kind-lab8 get pods -l app=frontend
```

5. Now restart the port-forward connection and then revisit the site.

```bash
kubectl --context kind-lab8 port-forward service/frontend 5000:5000
```

### Rollback Update (Part 9)

```bash
kubectl --context kind-lab8 rollout undo deployment/frontend
kubectl --context kind-lab8 rollout status deployment/frontend --timeout=120s
```

Then restart the port-forward connection again and revisit the site.

```bash
kubectl --context kind-lab8 port-forward service/frontend 5000:5000
```

This is a temporary rollback, you would need to reverse all the changes made in Part 8 for this rollback to persist when restarting the cluster.

## Horizontal Pod Autoscaling (HPA) (Part 11)

CPU metrics (upon which to base the HPA on) must be available. Check using

```bash
kubectl --context kind-lab8 top pods
```

If you get `error: Metrics API not available`, install the Metrics Server and add the certificate workaround for Metrics Server to skip checking the HPA node's certificate.

```bash
kubectl --context kind-lab8 apply -f https://github.com/kubernetes-sigs/metrics-server/releases/latest/download/components.yaml
kubectl --context kind-lab8 patch deployment metrics-server -n kube-system --type=json -p='[{"op":"add","path":"/spec/template/spec/containers/0/args/-","value":"--kubelet-insecure-tls"}]'
```

Now apply the HPA yaml.

```bash
kubectl --context kind-lab8 apply -f k8s/worker-hpa.yaml
```

To monitor the HPA continuously:

```bash
kubectl --context kind-lab8 get hpa worker -w
```

In a separate terminal, watch the pods continuously:

```bash
kubectl --context kind-lab8 get pods -l app=worker -w
```

Now run the high-load simulation script to induce the HPA to increase the number of worker pods.

```bash
kubectl --context kind-lab8 exec -i deployment/frontend -- python - < scripts/load_test.py
```

## Running with Docker Compose (Part 1 of lab)

This was the first implementation of running the word counter app, before the kubernetes local implementation was set up.

From within `lab8`, to start all the service containers run

```bash
docker compose up --build
```

You can then check the status of the containers in a separate terminal (also within `lab8`) by running:

```bash
docker compose ps
docker compose volumes
```

Once the containers are running, you can then submit requests for the word count service, by visiting `localhost:5000` in a browser.

Or to run from the cli in a separate terminal, you can follow this example request--the "text" would be adjusted as desired.

```bash
curl -sS http://localhost:5000/count \
  -H 'Content-Type: application/json' \
  -d '{"text":"Hello world hello"}'
```

This should return a response with the following structure:

```bash
{
  "id": "some-request-id",
  "status": "queued",
  "result_url": "/results/some-request-id"
}
```

The results can be retrieved via:

```bash
curl -sS http://localhost:5000/results/some-request-id
```

## Shutdown

To shut down the Docker containers use:

```bash
docker compose down
```

## Structure

Uses Flask and a simple Redis datastore like in the [Docker Quickstart](https://docs.docker.com/compose/gettingstarted/). Note don't need a custom storage Dockerfile, as Docker Compose runs the Redis image directly; i.e. the datastore container runs Redis, and the volume stores its files.

```
Browser → Flask frontend → Redis job queue
                               ↓
                         Worker 1 or 2
                               ↓
                         Redis results
                               ↓
Browser ← Flask frontend ← Read result by request ID
```
