/** @type {import("next").NextConfig} */
// Plain .mjs on purpose: the production runner (pnpm deploy) ships no
// devDependencies, and Next only needs TypeScript installed to load a .ts
// config file.
const nextConfig = {
  images: { remotePatterns: [{ protocol: "http", hostname: "localhost" }] },
};

export default nextConfig;
