import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'

const axePath = fileURLToPath(import.meta.resolve('axe-core/axe.min.js'))

// Audit the component under test on the production bundle, using the same
// local, disposable objects as the keyboard and authorization checks.
export async function checkAccessibility(page, selector) {
  await page.locator(selector).waitFor()
  if (!await page.evaluate(() => Boolean(window.axe))) await page.addScriptTag({ path: axePath })
  // The route fade-in can still be blending text with the backdrop after
  // data arrives. Check the rendered colors once all ancestors are opaque.
  await page.waitForFunction(root => {
    const element = document.querySelector(root)
    if (!element || document.documentElement.classList.contains('theme-switching')) return false
    for (let node = element; node; node = node.parentElement) {
      if (getComputedStyle(node).opacity !== '1') return false
    }
    // A newly enabled form can still be fading from its disabled color.
    // Exclude spinners so an unrelated request cannot block the audit.
    return !element.getAnimations({ subtree: true }).some(a =>
      a instanceof CSSTransition && ['opacity', 'color', 'background-color'].includes(a.transitionProperty) &&
      (a.pending || a.playState === 'running'))
  }, selector)
  const result = await page.evaluate(async root => {
    await document.fonts.ready
    const { violations } = await window.axe.run(root, {
      runOnly: { type: 'tag', values: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'] },
    })
    return {
      theme: document.documentElement.dataset.theme, width: innerWidth,
      problems: violations.map(v => ({
        rule: v.id, count: v.nodes.length, target: v.nodes[0]?.target, reason: v.nodes[0]?.failureSummary,
      })),
    }
  }, selector)
  assert.deepEqual(result.problems, [], ['Accessibility violations', selector, result.width, result.theme].join(' '))
  return result.theme
}

// Use the account menu so a new built-in theme is automatically checked.
export async function checkListThemes(page) {
  const trigger = page.locator('.app-account')
  const swatches = page.locator('.theme-swatch')
  await trigger.click()
  await swatches.first().waitFor()
  const count = await swatches.count()
  const checked = new Set()
  for (let i = 0; i < count; i++) {
    if (i > 0) await trigger.click()
    await swatches.nth(i).click()
    await page.keyboard.press('Escape')
    await swatches.first().waitFor({ state: 'hidden' })
    const theme = await checkAccessibility(page, '.resource-list')
    assert(theme && !checked.has(theme), 'Theme selection did not update')
    checked.add(theme)
    assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), 'Page overflow in ' + theme)
  }
}
