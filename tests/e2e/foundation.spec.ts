import { expect, test } from '@playwright/test'

test('root is the real accessible login, with no public signup or landing page', async ({ page }) => {
  const errors: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  const session = page.waitForResponse(response => response.url().endsWith('/api/v1/me'))
  await page.goto('/')
  expect((await session).status()).toBe(401)
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Entre na sua conta')
  await expect(page.getByRole('form', { name: 'Entrar na conta' })).toBeVisible()
  const width = page.viewportSize()?.width
  if (!width) throw new Error('Responsive acceptance requires an explicit viewport')
  if (width <= 800) {
    await expect(page.locator('.auth-story')).toBeHidden()
  } else {
    await expect(page.locator('.auth-story')).toBeVisible()
    const story = await page.locator('.auth-story').boundingBox()
    const login = await page.locator('.identity-panel').boundingBox()
    if (!story || !login) throw new Error('Desktop authentication layout must have two measurable panels')
    expect(story.x + story.width).toBeLessThanOrEqual(login.x)
  }
  await expect(page.getByRole('link', { name: /cadastr|registr|saiba mais/i })).toHaveCount(0)
  await expect(page.getByRole('button', { name: /cadastr|registr/i })).toHaveCount(0)
  await expect(page.getByRole('main')).toBeFocused()
  await page.keyboard.press('Shift+Tab')
  await expect(page.getByRole('link', { name: 'Ganiza — início' })).toBeFocused()
  await page.keyboard.press('Shift+Tab')
  const skip = page.getByRole('link', { name: 'Pular para o conteúdo' })
  await expect(skip).toBeFocused()
  await expect(skip).toBeInViewport()
  await expect(skip).toHaveCSS('outline-style', 'solid')
  await page.keyboard.press('Enter')
  await expect(page.getByRole('main')).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(page.getByLabel('Login', { exact: true })).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(page.getByLabel('Senha', { exact: true })).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(page.getByRole('button', { name: 'Entrar', exact: true })).toBeFocused()
  await expect(page.getByRole('button', { name: 'Entrar', exact: true })).toHaveCSS('outline-width', '3px')
  const controls = [page.getByLabel('Login', { exact: true }), page.getByLabel('Senha', { exact: true }),
    page.getByRole('button', { name: 'Entrar', exact: true })]
  let previousBottom = 0
  for (const control of controls) {
    await control.scrollIntoViewIfNeeded()
    await expect(control).toBeInViewport()
    const box = await control.boundingBox()
    if (!box) throw new Error('Visible login control has no measurable box')
    const top = box.y + await page.evaluate(() => scrollY)
    expect(box.height).toBeGreaterThanOrEqual(44)
    expect(top).toBeGreaterThanOrEqual(previousBottom)
    previousBottom = top + box.height
    expect(await control.evaluate(element => {
      const box = element.getBoundingClientRect()
      return document.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2) === element
    })).toBe(true)
  }
  const contrast = await page.getByRole('button', { name: 'Entrar', exact: true }).evaluate(element => {
    const style = getComputedStyle(element)
    const luminance = (color: string) => {
      const components = color.match(/\d+/g)
      if (!components || components.length !== 3) throw new Error(`Unexpected computed RGB color: ${color}`)
      const channels = components.map(Number).map(value => {
        const channel = value / 255
        return channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4
      })
      const [red, green, blue] = channels
      if (red === undefined || green === undefined || blue === undefined) throw new Error('Incomplete computed color')
      return red * 0.2126 + green * 0.7152 + blue * 0.0722
    }
    const foreground = luminance(style.color)
    const background = luminance(style.backgroundColor)
    return (Math.max(foreground, background) + 0.05) / (Math.min(foreground, background) + 0.05)
  })
  expect(contrast).toBeGreaterThanOrEqual(4.5)
  expect(await page.evaluate(() => getComputedStyle(document.documentElement).backgroundColor)).toBe('rgb(255, 255, 255)')
  expect(await page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue('--color-moss').trim())).toBe('#4a5d23')
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  expect(errors).toEqual([])
})
