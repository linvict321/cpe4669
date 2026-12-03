# Lab 8 - Distributed Word Count With Docker & Kubernetes

## To Run with Docker Engine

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

Then from within `lab8`, to start all the service containers run

```bash
docker compose up --build
```

You can then check the status of the containers in a separate terminal (also within `lab8`) by running:

```bash
docker compose ps
docker compose volumes
```

## Using the Word Count App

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

To then turn off the Docker Engine and its socket entirely:

```bash
sudo systemctl stop docker.service docker.socket
```

## Kubernetes

kubectl can be installed according to the kubernetes docs for cli cluster management. I used apt for WSL Ubuntu 22.04 (see [Install using native package management](https://kubernetes.io/docs/tasks/tools/install-kubectl-linux/))

Kind is used for local kubernetes environment management, which I installed via go within my WSL terminal (make sure go is installed first):

```bash
go install sigs.k8s.io/kind@v0.33.0
```

A cluster can then be created using

```bash
kind create cluster --name lab8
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
