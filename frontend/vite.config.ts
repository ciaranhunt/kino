import {defineConfig} from 'vite'
import vue from '@vitejs/plugin-vue'
export default defineConfig({plugins:[vue()],base:'/static/ui/',build:{outDir:'../internal/web/static/ui',emptyOutDir:true,rollupOptions:{output:{entryFileNames:'app.js'}}}})
