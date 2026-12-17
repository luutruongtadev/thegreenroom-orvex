import { defineConfig } from "vite";

// CodeMirror only serves the Modeler's expression editors. A chunk of its
// own is cached across Orvex releases and loads beside bpmn-js. bpmn-js
// keeps Vite's split so Operations loads only the viewer.
export default defineConfig({
  build: {
    chunkSizeWarningLimit: 600,
    rollupOptions: {
      output: {
        manualChunks(id) {
          if (
            /node_modules[\\/](@codemirror|@lezer|crelt|style-mod|w3c-keyname)[\\/]/.test(
              id,
            )
          )
            return "codemirror";
        },
      },
    },
  },
});
