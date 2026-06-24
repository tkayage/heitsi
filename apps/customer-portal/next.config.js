/** @type {import('next').NextConfig} */
const nextConfig = {
  reactStrictMode: true,
  // The shared UI kit ships as TypeScript source (@heitsi/ui exports ./src/index.ts), so Next
  // must transpile it through the app's compiler rather than expecting a pre-built dist.
  transpilePackages: ["@heitsi/ui"],
  // CUSTOMER_BFF_URL and all auth/OIDC secrets are server-only env (no NEXT_PUBLIC_ prefix),
  // so they are NOT listed here — Next only exposes NEXT_PUBLIC_* to the client bundle.
};

module.exports = nextConfig;
