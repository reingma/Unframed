import type { NextConfig } from "next";

// Standalone output is the server the Lambda container image runs.
const nextConfig: NextConfig = { output: "standalone" };

export default nextConfig;
