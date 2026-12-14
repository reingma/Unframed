.PHONY: setup dev-backend dev-frontend fmt check check-backend check-frontend check-skills check-perf check-terraform test test-backend test-frontend test-skills build build-backend build-frontend build-lambda deploy-go update-go queue-rebuild push-frontend deploy-frontend upload-content publish-snapshot invalidate check-edge test-deployed perf-edge test-e2e perf-build perf-run perf-run-frontend perf-record perf-compare perf-report perf-gate perf-content perf-locate perf-measure

GO_SKILL_FILES := $(wildcard .agents/skills/go-engineering/assets/*.go)

setup:
	cd backend && go mod download
	cd frontend && npm ci

dev-backend:
	cd backend && CONTENT_ROOT=$${CONTENT_ROOT:-../examples/site} GOEXPERIMENT=jsonv2 go run ./cmd/server

dev-frontend:
	cd frontend && npm run dev

fmt:
	cd backend && gofmt -w cmd internal
	cd frontend && npm run fmt
	gofmt -w $(GO_SKILL_FILES)

check: check-backend check-frontend check-skills check-perf

check-backend:
	cd backend && test -z "$$(gofmt -l cmd internal)"
	cd backend && GOEXPERIMENT=jsonv2 go vet ./...

check-frontend:
	cd frontend && npm run fmt:check
	cd frontend && npm run lint
	cd frontend && npm run typecheck

check-skills:
	test -z "$$(gofmt -l $(GO_SKILL_FILES))"
	GOEXPERIMENT=jsonv2 go vet $(GO_SKILL_FILES)

check-perf: perf-build
	backend/bin/perf validate

TERRAFORM_ROOTS := infra/terraform/bootstrap infra/terraform/environments/production infra/terraform/environments/staging

check-terraform:
	terraform fmt -check -recursive infra/terraform
	for root in $(TERRAFORM_ROOTS); do \
		grep -q 'required_version = "'"$$(cat infra/terraform/.terraform-version)"'"' $$root/versions.tf || { echo "$$root: required_version differs from infra/terraform/.terraform-version"; exit 1; }; \
		terraform -chdir=$$root init -backend=false -input=false -lockfile=readonly >/dev/null && terraform -chdir=$$root validate -no-color || exit 1; \
	done

test: test-backend test-frontend test-skills

test-backend:
	cd backend && GOEXPERIMENT=jsonv2 go test -race ./...

test-frontend:
	cd frontend && npm test

test-skills:
	GOEXPERIMENT=jsonv2 go test -race $(GO_SKILL_FILES)

build: build-backend build-frontend

build-backend:
	cd backend && GOEXPERIMENT=jsonv2 go build -o bin/server ./cmd/server

build-frontend:
	cd frontend && npm run build

# The Go Lambda and its snapshot bucket run in sa-east-1 (ADR 0010). These
# targets run with Gabriel's AWS credentials or, in the Deploy workflow, with
# the environment's deploy role (ADR 0013).
APP_REGION := sa-east-1
ENV_CHECK = @test -n "$(filter staging production,$(ENV))" || { echo "set ENV=staging or ENV=production"; exit 1; }
DOMAIN_staging := staging.blog.unframedworks.com
DOMAIN_production := blog.unframedworks.com

# Two Go Lambdas: cmd/lambda serves the API as unframed-<env>-backend, and
# cmd/build is the build Lambda, unframed-<env>-build (ADR 0015).
GO_LAMBDAS := lambda:backend build:build

build-lambda:
	@for cmd in $(foreach l,$(GO_LAMBDAS),$(firstword $(subst :, ,$(l)))); do \
		echo "building backend/bin/$$cmd/bootstrap.zip"; \
		(cd backend && GOEXPERIMENT=jsonv2 GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -tags lambda.norpc -trimpath -o bin/$$cmd/bootstrap ./cmd/$$cmd) && \
		(cd backend/bin/$$cmd && rm -f bootstrap.zip && zip -q bootstrap.zip bootstrap) || exit 1; \
	done

deploy-go: build-lambda
	$(MAKE) --no-print-directory update-go ENV=$(ENV)
	$(MAKE) --no-print-directory queue-rebuild ENV=$(ENV)

# Ships the zips build-lambda left; the Deploy workflow builds them once per run.
update-go:
	$(ENV_CHECK)
	@for pair in $(GO_LAMBDAS); do \
		cmd=$${pair%%:*}; fn=unframed-$(ENV)-$${pair#*:}; \
		test -f backend/bin/$$cmd/bootstrap.zip || { echo "no backend/bin/$$cmd/bootstrap.zip; run make build-lambda"; exit 1; }; \
		aws lambda update-function-code --region $(APP_REGION) --function-name $$fn \
			--zip-file fileb://backend/bin/$$cmd/bootstrap.zip --query 'join(` `, [FunctionName, CodeSha256])' --output text && \
		aws lambda wait function-updated-v2 --region $(APP_REGION) --function-name $$fn || exit 1; \
	done

# Asks the build Lambda to rebuild from the content bucket, so a Go deploy that
# changes rendering goes live without an upload.
queue-rebuild:
	$(ENV_CHECK)
	aws sqs send-message --region $(APP_REGION) --queue-url https://sqs.$(APP_REGION).amazonaws.com/$(ACCOUNT_ID)/unframed-$(ENV)-builds \
		--message-body '{"trigger":"deploy"}' --query MessageId --output text

# The Next.js image is tagged with the commit, so the worktree must be clean.
# Staging pushes it; production reuses the same tag.
FRONTEND_TAG ?= $(shell git rev-parse --short=12 HEAD)
FRONTEND_REPOSITORY = $$(aws sts get-caller-identity --query Account --output text).dkr.ecr.$(APP_REGION).amazonaws.com/unframed-frontend

push-frontend:
	@test -z "$$(git status --porcelain -- frontend)" || { echo "commit or remove the frontend changes first"; exit 1; }
	@repo=$(FRONTEND_REPOSITORY); \
	if aws ecr describe-images --region $(APP_REGION) --repository-name unframed-frontend --image-ids imageTag=$(FRONTEND_TAG) >/dev/null 2>&1; then \
		echo "$$repo:$(FRONTEND_TAG) already pushed"; \
	else \
		aws ecr get-login-password --region $(APP_REGION) | docker login --username AWS --password-stdin $${repo%%/*} && \
		docker build --network=host --platform linux/amd64 --provenance=false -t $$repo:$(FRONTEND_TAG) frontend && \
		docker push $$repo:$(FRONTEND_TAG); \
	fi

# Production also tags its image production-<sha>, which the ECR lifecycle
# policy keeps however many images staging pushes.
deploy-frontend: push-frontend
	$(ENV_CHECK)
	@if [ "$(ENV)" = production ] && ! aws ecr describe-images --region $(APP_REGION) --repository-name unframed-frontend \
		--image-ids imageTag=production-$(FRONTEND_TAG) >/dev/null 2>&1; then \
		image="aws ecr batch-get-image --region $(APP_REGION) --repository-name unframed-frontend --image-ids imageTag=$(FRONTEND_TAG) --output text --query"; \
		aws ecr put-image --region $(APP_REGION) --repository-name unframed-frontend --image-tag production-$(FRONTEND_TAG) \
			--image-manifest "$$($$image 'images[0].imageManifest')" \
			--image-manifest-media-type "$$($$image 'images[0].imageManifestMediaType')" --query imageId.imageTag --output text; \
	fi
	aws lambda update-function-code --region $(APP_REGION) --function-name unframed-$(ENV)-frontend \
		--image-uri $(FRONTEND_REPOSITORY):$(FRONTEND_TAG) --query 'join(` `, [FunctionName, CodeSha256])' --output text
	aws lambda wait function-updated-v2 --region $(APP_REGION) --function-name unframed-$(ENV)-frontend
	$(MAKE) --no-print-directory invalidate ENV=$(ENV)

ACCOUNT_ID = $$(aws sts get-caller-identity --query Account --output text)

# Uploads a content directory to the environment's versioned content bucket
# (ADR 0014). Hidden files and directories are skipped, but .configuration
# files outside hidden directories are content. The last matching filter wins.
upload-content:
	$(ENV_CHECK)
	@test -n "$(CONTENT)" || { echo "set CONTENT to the content directory"; exit 1; }
	aws s3 sync "$$(realpath "$(CONTENT)")" "s3://unframed-$(ENV)-content-$(ACCOUNT_ID)" --region $(APP_REGION) --delete \
		--no-follow-symlinks \
		--exclude '.*' --exclude '*/.*' --include '.configuration' --include '*/.configuration' \
		--exclude '.*/*' --exclude '*/.*/*'

# Builds the environment's content bucket, or the CONTENT directory if set.
publish-snapshot:
	$(ENV_CHECK)
	cd backend && AWS_REGION=$(APP_REGION) GOEXPERIMENT=jsonv2 go run ./cmd/publish \
		$(if $(CONTENT),-content $(abspath $(CONTENT)),-content-bucket unframed-$(ENV)-content-$(ACCOUNT_ID)) \
		-bucket unframed-$(ENV)-snapshots-$(ACCOUNT_ID)
	$(MAKE) --no-print-directory invalidate ENV=$(ENV)

# CloudFront keeps public pages until an invalidation (ADR 0012), so every
# publish and frontend deploy ends with one, and waits until it completes.
# DISTRIBUTION_ID skips the lookup, which the deploy role may not make.
invalidate:
	$(ENV_CHECK)
	@id=$${DISTRIBUTION_ID:-$$(aws cloudfront list-distributions --query "DistributionList.Items[?Comment=='unframed-$(ENV)-edge'].Id | [0]" --output text)}; \
		test -n "$$id" && test "$$id" != None || { echo "no CloudFront distribution unframed-$(ENV)-edge"; exit 1; }; \
		inv=$$(aws cloudfront create-invalidation --distribution-id $$id --paths '/*' --query Invalidation.Id --output text) && \
		echo "invalidation $$inv" && aws cloudfront wait invalidation-completed --distribution-id $$id --id $$inv

check-edge:
	$(ENV_CHECK)
	EDGE_DOMAIN=$(DOMAIN_$(ENV)) infra/terraform/check-edge.sh $(ENV)

# Content-independent browser checks against a deployed environment.
test-deployed:
	$(ENV_CHECK)
	cd frontend && DEPLOYED_URL=https://$(DOMAIN_$(ENV)) npm run test:deployed

perf-edge:
	$(ENV_CHECK)
	perf/edge-latency.sh $(ENV)

test-e2e: build
	cd frontend && npm run test:e2e

perf-build:
	cd backend && GOEXPERIMENT=jsonv2 go build -o bin/perf ./cmd/perf

ifndef PERF_RUN
PERF_RUN := perf/runs/$(shell date -u +%Y%m%dT%H%M%S)
endif

perf-run: perf-build build
	content=$$(backend/bin/perf content-hash) && \
	backend/bin/perf run --run $(PERF_RUN) && \
	cd frontend && PERF_RUN_DIR=$(PERF_RUN) PERF_CONTENT_HASH=$$content npm run perf

perf-run-frontend: perf-build build
	backend/bin/perf validate
	content=$$(backend/bin/perf content-hash) && \
	cd frontend && PERF_RUN_DIR=$(PERF_RUN) PERF_CONTENT_HASH=$$content npm run perf

perf-content: perf-build
	rm -rf perf/content
	backend/bin/perf content --out perf/content

perf-record: perf-build
	backend/bin/perf compress --tag $(TAG)

perf-measure:
	perf/measure.sh $(TAG) $(if $(filter 1,$(PUSH)),--push)

perf-locate: perf-build
	backend/bin/perf locate $(RECORD)

perf-compare: perf-build
	backend/bin/perf compare

perf-report: perf-build
	backend/bin/perf report --out perf/reports/comparison.html

ifndef PERF_BASE
PERF_BASE := origin/main
endif
ifndef PERF_HEAD
PERF_HEAD := HEAD
endif

perf-gate: perf-build
	backend/bin/perf gate --base $(PERF_BASE) --head $(PERF_HEAD)
