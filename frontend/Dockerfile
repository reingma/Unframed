# The Next.js standalone server on Lambda Web Adapter (ADR 0011).
# Build from the repository root: make push-frontend
FROM node:26.11.1-bookworm-slim AS build
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm install -g npm@12.2.0 && npm ci
COPY . .
RUN npm run build

FROM node:26.11.1-bookworm-slim
COPY --from=public.ecr.aws/awsguru/aws-lambda-adapter:1.1.0 /lambda-adapter /opt/extensions/lambda-adapter
WORKDIR /app
ENV NODE_ENV=production PORT=8080 HOSTNAME=0.0.0.0 \
    AWS_LWA_PORT=8080 AWS_LWA_READINESS_CHECK_PROTOCOL=tcp
COPY --from=build /app/.next/standalone ./
COPY --from=build /app/.next/static ./.next/static
COPY --from=build /app/src/edge-cache.mjs ./
CMD ["node", "--import", "./edge-cache.mjs", "server.js"]
