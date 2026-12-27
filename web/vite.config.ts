import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

const server = "http://localhost:8080";

export default defineConfig({
  plugins: [react()],
  // Keep .gitkeep, which lets the Go package compile before the first build.
  build: { outDir: "dist", emptyOutDir: false },
  server: { proxy: { "/api": server, "/auth": server } },
});
