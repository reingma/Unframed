# 0013: Code deploys from GitHub Actions

- Status: accepted
- Date: 2026-12-01
- Work: [ENG-60](https://linear.app/unframed-blog/issue/ENG-60)

## Context

[ADR 0009](0009-terraform-roots-and-environments.md) keeps Terraform on
Gabriel's machine, and code shipped by hand with `make deploy-go` and
`make deploy-frontend`. GitHub Actions should ship code after a merge without
stored AWS keys and without being able to change infrastructure, and
production should run only what staging has passed.

## Decision

- Each environment's Terraform creates a deploy role, `unframed-<env>-deploy`.
  Its trust accepts GitHub OIDC tokens only for
  `repo:reingma/Unframed:environment:<env>`, so only a job in that GitHub
  environment can assume it. A shared role was rejected because a staging job
  could then deploy production.
- The roles may update the code of the environment's two functions and
  invalidate its distribution. Staging may push to `unframed-frontend` and log
  in to public ECR for the adapter base image. Production may only add a tag
  to an image already pushed, so it uploads no layers. Neither may touch IAM,
  Terraform state, S3, function configuration or distributions.
- The Deploy workflow, separate from CI, starts when CI passes on a push to
  `main`, or by hand for a commit on `main`. It builds the Go zip once.
  Staging pushes the image tagged with the commit, deploys both functions,
  waits for the invalidation and runs `check-edge` and a content-independent
  Playwright suite. Production waits for approval in its environment, then
  ships the same zip and the same image tagged `production-<sha>`. Deploying on
  every push alongside CI was rejected because it ships commits that fail CI.
- Alarms email through SNS: Lambda `Errors` for both functions and CloudFront
  `5xxErrorRate` per environment, inside the free 10 alarms. A failed deploy
  or invalidation fails the run, which GitHub reports.

## Consequences

- A merge reaches staging without manual steps; production needs an approver
  on the `production` environment, which Terraform does not manage.
- The workflow reads each environment's distribution ID and Function URL from
  GitHub environment variables, which must match the Terraform outputs.
- Rollback is a manual run for an earlier commit, as long as ECR still keeps
  its image.
- Terraform changes, content publishing and the deploy roles themselves still
  need Gabriel's credentials.
