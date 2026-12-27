import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

// Keep .gitkeep, which lets the Go package compile before the first build.
export default defineConfig({ plugins: [react()], build: { outDir: "dist", emptyOutDir: false } });
