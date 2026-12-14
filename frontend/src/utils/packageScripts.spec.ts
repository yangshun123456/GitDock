import { describe, expect, it } from 'vitest'
import {
  buildScriptRunCommand,
  detectPackageManager,
  getPackageJsonWorkDir,
  isPackageJsonPath,
  parsePackageJsonScripts
} from './packageScripts'

const SAMPLE_PKG = `{
  "name": "bw-med-platform",
  "private": true,
  "version": "0.0.0",
  "type": "module",
  "packageManager": "pnpm@10.11.0",
  "engines": {
    "node": "^20.19.0 || ^22.13.0 || >=24"
  },
  "scripts": {
    "lint": "eslint apps packages tools vite.config.ts eslint.config.js --max-warnings 0",
    "test": "node --test packages/*/tests/*.test.mjs apps/mobile/*/tests/*.test.mjs",
    "preview": "vite preview",
    "format:check": "prettier --check apps packages tools \\"*.{js,ts,html,json}\\"",
    "build": "pnpm typecheck && vite build",
    "build:app": "pnpm typecheck && node tools/build-app.mjs",
    "typecheck": "vue-tsc --noEmit -p tsconfig.app.json && tsc --noEmit -p tsconfig.node.json",
    "format": "prettier --write apps packages tools \\"*.{js,ts,html,json}\\"",
    "dev": "vite"
  },
  "dependencies": {
    "vue": "3.5.17"
  }
}`

describe('packageScripts', () => {
  it('recognizes root and nested package.json paths', () => {
    expect(isPackageJsonPath('package.json')).toBe(true)
    expect(isPackageJsonPath('agent-gateway-front/package.json')).toBe(true)
    expect(isPackageJsonPath('apps\\web\\package.json')).toBe(true)
    expect(isPackageJsonPath('package-lock.json')).toBe(false)
    expect(isPackageJsonPath('src/package.json.bak')).toBe(false)
  })

  it('parses all top-level scripts with exact 1-based line numbers including escaped quotes', () => {
    const scripts = parsePackageJsonScripts(SAMPLE_PKG)
    expect(scripts).toEqual([
      { name: 'lint', command: 'eslint apps packages tools vite.config.ts eslint.config.js --max-warnings 0', line: 11 },
      { name: 'test', command: 'node --test packages/*/tests/*.test.mjs apps/mobile/*/tests/*.test.mjs', line: 12 },
      { name: 'preview', command: 'vite preview', line: 13 },
      { name: 'format:check', command: 'prettier --check apps packages tools "*.{js,ts,html,json}"', line: 14 },
      { name: 'build', command: 'pnpm typecheck && vite build', line: 15 },
      { name: 'build:app', command: 'pnpm typecheck && node tools/build-app.mjs', line: 16 },
      { name: 'typecheck', command: 'vue-tsc --noEmit -p tsconfig.app.json && tsc --noEmit -p tsconfig.node.json', line: 17 },
      { name: 'format', command: 'prettier --write apps packages tools "*.{js,ts,html,json}"', line: 18 },
      { name: 'dev', command: 'vite', line: 19 }
    ])
  })

  it('ignores non-top-level scripts objects and malformed JSON gracefully', () => {
    const nested = `{
  "config": {
    "scripts": {
      "fake": "echo nope"
    }
  },
  "scripts": {
    "dev": "vite"
  }
}`
    expect(parsePackageJsonScripts(nested)).toEqual([{ name: 'dev', command: 'vite', line: 8 }])
    expect(parsePackageJsonScripts('{ broken json')).toEqual([])
  })

  it('detects packageManager field, lockfile fallback, workDir, and builds run command', () => {
    expect(detectPackageManager(SAMPLE_PKG)).toBe('pnpm')
    expect(detectPackageManager('{"packageManager":"yarn@4.1.0"}')).toBe('yarn')
    expect(detectPackageManager('{"name":"a"}', ['pnpm-lock.yaml'])).toBe('pnpm')
    expect(detectPackageManager('{"name":"a"}', ['yarn.lock'])).toBe('yarn')
    expect(detectPackageManager('{"name":"a"}', ['bun.lockb'])).toBe('bun')
    expect(detectPackageManager('{"name":"a"}', [])).toBe('npm')

    expect(getPackageJsonWorkDir('package.json')).toBe('')
    expect(getPackageJsonWorkDir('agent-gateway-front/package.json')).toBe('agent-gateway-front')

    expect(buildScriptRunCommand('pnpm', 'build:app')).toBe('pnpm run build:app')
    expect(buildScriptRunCommand('npm', 'dev')).toBe('npm run dev')
    expect(buildScriptRunCommand('pnpm', 'my script')).toBe('pnpm run "my script"')
  })
})
