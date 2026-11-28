import type { NextConfig } from "next";

// ENG-55 spike: standalone output for the Lambda container image.
const nextConfig: NextConfig = { output: "standalone" };

export default nextConfig;
