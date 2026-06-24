/** @type {import('next').NextConfig} */
const nextConfig = {
  reactStrictMode: true,
  // ADMIN_BFF_URL and all auth/OIDC secrets are server-only env (no NEXT_PUBLIC_ prefix),
  // so they are NOT listed here — Next only exposes NEXT_PUBLIC_* to the client bundle.
};

module.exports = nextConfig;
