import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import { help } from './help-plugin.ts'

export default defineConfig({
  plugins: [vue(), help()],
  server: {
    proxy: { '/api': 'http://localhost:8080', '/healthz': 'http://localhost:8080' },
    fs: { allow: ['..'] }, // the pictures of the help are in ../docs
  },
  build: {
    outDir: 'dist',
    emptyOutDir: false,
    rolldownOptions: {
      output: {
        // Apart from the files of the app, so that the service worker leaves them alone.
        assetFileNames: (a) => (a.originalFileNames.some((f) => /docs\/(images|brand)\//.test(f)) ? 'assets/help/[name]-[hash][extname]' : 'assets/[name]-[hash][extname]'),
      },
    },
  },
})
