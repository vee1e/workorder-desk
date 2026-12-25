/// <reference types="vitest/config" />
import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

const proxyTarget = process.env.VITE_PROXY_TARGET ?? 'http://localhost:4000';
const proxyHeaders = process.env.VITE_PROXY_HOST ? { Host: process.env.VITE_PROXY_HOST } : undefined;
const proxyRule = { target: proxyTarget, changeOrigin: !proxyHeaders, headers: proxyHeaders };

export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    proxy: { '/api': proxyRule, '/health': proxyRule, '/ready': proxyRule },
  },
  test: { environment: 'jsdom', globals: true, css: false },
});
