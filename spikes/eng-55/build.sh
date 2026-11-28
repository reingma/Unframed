#!/usr/bin/env bash
# Builds the ENG-55 spike artifacts: the Go Lambda zip, the publish and
# measure tools, and (with IMAGE_TAG and ECR_URL set) pushes the Next.js image.
set -euo pipefail
cd "$(dirname "$0")/../.."
export GOEXPERIMENT=jsonv2
(cd backend && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -tags lambda.norpc -o bin/spike-lambda/bootstrap ./cmd/spike-lambda)
(cd backend/bin/spike-lambda && rm -f ../spike-lambda.zip && zip -q ../spike-lambda.zip bootstrap)
(cd backend && go build -o bin/spike-publish ./cmd/spike-publish && go build -o bin/spike-measure ./cmd/spike-measure)
if [[ -n "${IMAGE_TAG:-}" ]]; then
  : "${ECR_URL:?set ECR_URL to the ecr_repository_url output}"
  region=${ECR_URL#*.dkr.ecr.}; region=${region%%.*}
  aws ecr get-login-password --region "$region" | docker login --username AWS --password-stdin "${ECR_URL%%/*}"
  docker build --network=host --platform linux/amd64 --provenance=false -f spikes/eng-55/Dockerfile -t "$ECR_URL:$IMAGE_TAG" frontend
  docker push "$ECR_URL:$IMAGE_TAG"
fi
