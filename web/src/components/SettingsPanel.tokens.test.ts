/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { describe, it, expect } from 'vitest'

// jsdom computes no layout: a var(--X) pointing at an undefined token renders
// unstyled and NO component test can see it (RULES -> Tests: a green suite is not
// visual acceptance). Read the real bytes; refuse to judge if the read is empty.
describe('SettingsPanel.css — design-token references', () => {
  it('references only tokens defined in tokens.css', () => {
    const css = readFileSync('src/components/SettingsPanel.css', 'utf8')
    const tokens = readFileSync('src/tokens.css', 'utf8')
    const used = [...css.matchAll(/var\(\s*(--[a-z0-9-]+)/g)].map((m) => m[1])
    const defined = new Set([...tokens.matchAll(/(--[a-z0-9-]+)\s*:/g)].map((m) => m[1]))
    // Anti-vacuity: an empty read must FAIL here, never report "no missing tokens".
    expect(used.length, `css bytes=${css.length} cwd=${process.cwd()}`).toBeGreaterThan(0)
    expect(defined.size, `tokens bytes=${tokens.length}`).toBeGreaterThan(20)
    const missing = [...new Set(used)].filter((n) => !defined.has(n))
    expect(missing).toEqual([])
  })
})
