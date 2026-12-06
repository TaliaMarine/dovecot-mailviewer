import { expect, test } from '@playwright/test'

// Guard: a runtime error in this flow (the iframe reloads and re-measures) would put Vite's error overlay over the app.
test('no dev error overlay after loading remote images', async ({ page }) => {
  await page.goto('/m')
  await page.getByRole('option').first().waitFor()
  await page.getByRole('combobox', { name: 'Search mail' }).fill('bundle:newsletters ')
  await page.getByRole('option').first().click()
  await page.getByRole('button', { name: 'Load images for this message' }).click()
  await page.waitForTimeout(800)
  expect(await page.locator('vite-error-overlay').count()).toBe(0)
})
