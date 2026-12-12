/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { describe, it, expect } from 'vitest'

// jsdom computes no layout: a raw font-size or an undefined token renders wrong
// and NO component test can see it (RULES -> Tests: a green suite is not visual
// acceptance). Read the real bytes; refuse to judge if the read is empty.
describe('DraftsArea.css — design-token references', () => {
  it('references only tokens defined in tokens.css', () => {
    const css = readFileSync('src/components/DraftsArea.css', 'utf8')
    const tokens = readFileSync('src/tokens.css', 'utf8')
    const used = [...css.matchAll(/var\(\s*(--[a-z0-9-]+)/g)].map((m) => m[1])
    const defined = new Set([...tokens.matchAll(/(--[a-z0-9-]+)\s*:/g)].map((m) => m[1]))
    expect(used.length, `css bytes=${css.length} cwd=${process.cwd()}`).toBeGreaterThan(0)
    expect(defined.size, `tokens bytes=${tokens.length}`).toBeGreaterThan(20)
    expect([...new Set(used)].filter((n) => !defined.has(n))).toEqual([])
  })

  it('names no raw typography value', () => {
    const css = readFileSync('src/components/DraftsArea.css', 'utf8')
    expect(css.length).toBeGreaterThan(0)
    const sizes = [...css.matchAll(/font-size:\s*([^;]+);/g)].map((m) => m[1].trim())
    expect(sizes.length, 'the stylesheet must declare typography to be judged').toBeGreaterThan(0)
    expect(sizes.filter((v) => !v.startsWith('var('))).toEqual([])
  })
  it('declares transition and highlight properties', () => {
    const css = readFileSync('src/components/DraftsArea.css', 'utf8')
    expect(css.length).toBeGreaterThan(0)
    // The visual language requires transitions on interactive items and a
    // highlighted state for the selected item. Removing either is a regression.
    expect(css).toContain('transition:')
    // All three properties must be INSIDE the [aria-current] block, not just
    // present anywhere in the file (the queue/detail panels also use these tokens).
    const ariaBlock = css.match(/\.drafts-area-item\[aria-current="true"\]\s*\{[^}]+\}/s)
    expect(ariaBlock, 'aria-current block missing').not.toBeNull()
    expect(ariaBlock![0]).toContain('border-color')
    expect(ariaBlock![0]).toContain('background-color')
    expect(ariaBlock![0]).toContain('box-shadow')
  })
})
