// 站点壳链接改写层的判据测试（node --test）。
//
// 判据不止「改对了」，更要「**没多改**」——改写层若把不该改的链接也改了，
// 会把真相源里的仓内链接指错，读者点进去看到错误页面。这类缺陷编译期不可见、
// 运行时也只是「链接指向不对」，所以必须钉死。
//
// 覆盖：
//   - 三类映射各自命中（站内页 / GitHub 永久链接）；
//   - 查询串与锚点保留（只换路径部分）；
//   - 外部 URL、协议相对 URL、纯锚点**原样不动**；
//   - 未进映射表的相对链接**原样保留**（负对照：不得猜、不得静默改写）；
//   - 映射表里的每个站内目标都**真实存在站内页**（防止映射表漂移成死链）。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { existsSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { rewriteHref, hubLinkMap } from './hub-link-rewrite.mjs'

const here = dirname(fileURLToPath(import.meta.url))
const siteRoot = resolve(here, '..')

test('映射表里的站内目标都真实存在站内页（映射表漂移守卫）', () => {
  for (const [from, to] of Object.entries(hubLinkMap)) {
    if (!to.startsWith('/')) continue
    // /guide/error-codes → docs-site/guide/error-codes.md
    const pageFile = resolve(siteRoot, to.replace(/^\//, '') + '.md')
    assert.ok(
      existsSync(pageFile),
      `映射目标不存在站内页: ${from} → ${to}(期望 ${pageFile})`
    )
  }
})

test('跨站链接改写成站内路由', () => {
  assert.equal(
    rewriteHref('../docs-site/guide/error-codes.md', hubLinkMap),
    '/guide/error-codes'
  )
  assert.equal(
    rewriteHref('../docs-site/guide/pigeonbeam.md', hubLinkMap),
    '/guide/pigeonbeam'
  )
})

test('站内有对应页的同目录链接改写', () => {
  assert.equal(rewriteHref('ENVIRONMENT_VARIABLES.md', hubLinkMap), '/guide/environment')
  assert.equal(rewriteHref('API-TOKENS.md', hubLinkMap), '/reference/api-tokens')
})

test('站内无对应页的链接改写成 GitHub 永久链接（指站内是死路）', () => {
  assert.equal(
    rewriteHref('API-UPLOAD-INTEGRATION.md', hubLinkMap),
    'https://github.com/pigeonbox/pigeonbox/blob/main/docs/API-UPLOAD-INTEGRATION.md'
  )
  assert.equal(
    rewriteHref('../README.md', hubLinkMap),
    'https://github.com/pigeonbox/pigeonbox#readme'
  )
})

test('查询串与锚点保留，只换路径部分', () => {
  assert.equal(
    rewriteHref('../docs-site/guide/error-codes.md#code-10010', hubLinkMap),
    '/guide/error-codes#code-10010'
  )
  assert.equal(
    rewriteHref('../docs-site/guide/error-codes.md?x=1', hubLinkMap),
    '/guide/error-codes?x=1'
  )
})

test('外部/协议相对/纯锚点链接原样不动', () => {
  const untouched = [
    'https://github.com/pigeonbox/p2p',
    'http://example.com/a',
    '//example.com/a',
    '#配置优先级',
    'mailto:a@b.c',
  ]
  for (const href of untouched) {
    assert.equal(rewriteHref(href, hubLinkMap), null, `不该改写: ${href}`)
  }
})

test('负对照：未进映射表的相对链接原样保留（不得猜、不得静默改写）', () => {
  // 这条若被"顺手"改写（例如按 basename 猜测站内页），会把读者带到错误页面。
  assert.equal(rewriteHref('SOME-UNKNOWN.md', hubLinkMap), null)
  assert.equal(rewriteHref('../docs-site/guide/not-a-real-page.md', hubLinkMap), null)
  assert.equal(rewriteHref('./relative-without-mapping.md', hubLinkMap), null)
})

test('空值与非字符串输入不崩（返回 null = 不改写）', () => {
  assert.equal(rewriteHref('', hubLinkMap), null)
  assert.equal(rewriteHref(undefined, hubLinkMap), null)
  assert.equal(rewriteHref(null, hubLinkMap), null)
})
