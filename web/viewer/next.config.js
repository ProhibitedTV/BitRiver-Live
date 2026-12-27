const basePath = process.env.NEXT_VIEWER_BASE_PATH?.trim();

/** @type {import('next').NextConfig} */
const nextConfig = {
  reactStrictMode: true,
  transpilePackages: ["bitcoin-address-validation", "base58-js", "sha256-uint8array"],
  env: {
    NEXT_PUBLIC_VIEWER_BASE_PATH: basePath ? basePath : ""
  },
  images: {
    unoptimized: true
  },
  output: "standalone",
  basePath: basePath ? basePath : undefined
};

module.exports = nextConfig;
