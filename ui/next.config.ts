import type { NextConfig } from "next";
import { PHASE_DEVELOPMENT_SERVER } from "next/constants";

// "next build" makes static files that smologdb's router serves at /ui/. "next dev" serves
// the page itself and passes the two query paths on to a running router.
export default function config(phase: string): NextConfig {
  const base: NextConfig = {
    turbopack: {
      rules: {
        "*.css": {
          loaders: ["@tailwindcss/turbopack"],
          as: "*.css",
        },
      },
    },
  };
  if (phase === PHASE_DEVELOPMENT_SERVER) {
    const router = process.env.SMOLOGDB_ROUTER ?? "http://127.0.0.1:9000";
    return {
      ...base,
      rewrites: async () => ["select", "hits"].map((p) => ({ source: `/${p}`, destination: `${router}/${p}` })),
    };
  }
  // A fixed build id, so rebuilding unchanged code gives the same files to commit.
  return { ...base, output: "export", basePath: "/ui", generateBuildId: async () => "smologdb" };
}
