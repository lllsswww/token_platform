import { readFileSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

const here = dirname(fileURLToPath(import.meta.url))

function readLocalEnv() {
  const vars = {}
  try {
    const text = readFileSync(resolve(here, '../configs/local.env'), 'utf8')
    for (const line of text.split(/\r?\n/)) {
      const trim = line.trim()
      if (!trim || trim.startsWith('#')) continue
      const i = trim.indexOf('=')
      if (i < 1) continue
      vars[trim.slice(0, i)] = trim.slice(i + 1).trim()
    }
  } catch {
    // configs/local.env is optional; fall back to the program defaults
  }
  return vars
}

function httpAddr(value, fallback) {
  const raw = (value || fallback).trim()
  if (/^https?:\/\//i.test(raw)) return raw.replace(/\/$/, '')
  return `http://${raw}`
}

const local = readLocalEnv()
const controlPlane = httpAddr(local.CP_HTTP_ADDR, '127.0.0.1:8081')
const gateway = httpAddr(local.GW_HTTP_ADDR, '127.0.0.1:8080')
const aiBase = `${httpAddr(local.AI_HTTP_ADDR, '127.0.0.1:8085')}/v1`
process.env.VITE_GATEWAY_URL = gateway
process.env.VITE_AI_BASE_URL = aiBase

export default defineConfig({
  plugins: [vue()],
  define: {
    'import.meta.env.VITE_GATEWAY_URL': JSON.stringify(gateway),
    'import.meta.env.VITE_AI_BASE_URL': JSON.stringify(aiBase),
  },
  build: {
    rollupOptions: {
      output: {
        // framework code changes rarely: keep it in its own long-cached file
        manualChunks(id) {
          if (id.includes('node_modules/vue') || id.includes('node_modules/@vue') || id.includes('node_modules/vue-router')) {
            return 'vendor'
          }
          return undefined
        },
      },
    },
  },
  test: {
    environment: 'jsdom',
    include: ['src/**/*.test.js'],
  },
  server: {
    host: '127.0.0.1',
    port: 5173,
    proxy: {
      '/api': controlPlane,
      '/internal': controlPlane,
    },
  },
})
