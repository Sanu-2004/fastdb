import { defineConfig, loadEnv } from "vite";

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, ".", "FASTDB_");
  const target = env.FASTDB_DEV_BACKEND || "http://127.0.0.1:8080";
  return {
    server: {
      host: "127.0.0.1",
      strictPort: true,
      proxy: { "/api": { target }, "/ready": { target }, "/docs": { target } },
    },
  };
});
