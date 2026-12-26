import assert from 'node:assert/strict'
import { chromium } from 'playwright-core'
import { checkAccessibility } from './accessibility.mjs'
import { createConsolePage, signIn } from './testClient.mjs'

const desktop = { width: 1440, height: 950 }
const mobile = { width: 320, height: 760 }

// Select through the account menu, then reopen the routes to exercise
// persisted themes on the production bundle, including portal dialogs.
async function checkLanguage(browser, url, password, clusterId, language) {
  const { context, page, errors } = await createConsolePage(browser, url, language)
  await page.setViewportSize(desktop)
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await signIn(page, 'admin', password)
  const button = (en, zh) => page.getByRole('button', { name: language === 'zh' ? zh : en, exact: true })
  const menu = page.locator('.app-account')
  const swatches = page.locator('.theme-swatch')
  await menu.click()
  await swatches.first().waitFor()
  const count = await swatches.count()
  const checked = new Set()
  let samples = 0
  for (let i = 0; i < count; i++) {
    if (i > 0) await menu.click()
    await swatches.nth(i).click()
    await page.keyboard.press('Escape')
    await swatches.first().waitFor({ state: 'hidden' })
    const theme = await page.evaluate(() => document.documentElement.dataset.theme)
    assert(theme && !checked.has(theme), 'Theme did not change')
    checked.add(theme)
    const review = async (selector = 'main') => {
      for (const size of [desktop, mobile]) {
        await page.setViewportSize(size)
        assert.equal(await checkAccessibility(page, selector), theme)
        assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
          [language, theme, new URL(page.url()).pathname, size.width, 'page overflow'].join(' '))
        samples++
      }
      await page.setViewportSize(desktop)
    }

    await page.goto('/projects')
    await page.locator('main dl').first().waitFor()
    await review()
    await page.goto('/provision/rollouts')
    await page.getByRole('progressbar').waitFor()
    await review()
    await button('New rollout', '新建升级计划').click()
    await button('Save draft', '保存草稿').waitFor()
    await page.locator('main form select').nth(1).waitFor()
    await review()
    await page.goto('/admin/plugins')
    await page.getByText(/^runbook · /).waitFor()
    await review()
    await page.goto('/volume-recovery?targetCluster=' + clusterId)
    const evidence = button('Drill evidence', '演练报告').first()
    await evidence.waitFor()
    await review()
    await evidence.click()
    await page.getByText(language === 'zh' ? '清理前核对' : 'Before cleanup', { exact: true }).waitFor()
    await review('[role="dialog"]')
    await page.keyboard.press('Escape')
    await page.goto('/admin/settings')
    await page.getByText(/OpenID Connect/).first().waitFor()
    await review()
  }
  assert.deepEqual(errors, [])
  await context.close()
  console.log(language, checked.size, 'themes checked,', samples, 'accessibility checks')
}

export async function consoleThemeChecks(url, password, clusterId) {
  const browser = await chromium.launch({ executablePath: process.env.CILIKUBE_TEST_CHROMIUM || undefined })
  try {
    for (const language of ['zh', 'en']) await checkLanguage(browser, url, password, clusterId, language)
  } finally {
    await browser.close()
  }
}
