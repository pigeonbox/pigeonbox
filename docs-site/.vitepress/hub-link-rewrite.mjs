// 被 include 的 hub 文档跨站链接改写（站点壳层，markdown-it 插件）。
//
// 背景与根因：
//   站点内容页是「壳」，正文用 VitePress 的 <!--@include: ../../docs/X.md-->
//   原样引入 hub 仓 docs/ 目录的真相源。**include 是纯文本替换**——引入后
//   链接的相对基准从「hub 仓 docs/ 目录」变成「站点壳所在目录」。
//   hub 文档为在 GitHub 上可直接浏览，跨站链接写的是 GitHub 视角的相对路径
//   （如 docs/UPLOAD-PROTOCOL.md 里的 ../docs-site/guide/error-codes.md：
//   相对 hub 仓 docs/ 解析到 docs-site/guide/error-codes.md，GitHub 上有效）。
//   但 include 进 docs-site/reference/upload-protocol.md 后，同一串相对路径
//   相对站点壳解析成 docs-site/docs-site/guide/error-codes.md ⇒ 站内死链。
//   实弹：站点仓「Deploy Docs Site」工作流连红 7 次（hub#547），构建门禁
//   （死链即构建失败）把整条发布链卡住。
//
// 为什么在站点壳改写、而不改 hub 真相源：
//   hub docs/ 是公开仓真相源，链接须在 GitHub 上直接可用；改成站内绝对路由
//   （/guide/error-codes）会让 GitHub 视图 404 —— 那是拿一边的正确换另一边的
//   正确。真相源不动、由站点壳在构建期翻译，是唯一两边都对的做法。
//
// 为什么用显式映射表、而不是通用路径解析：
//   通用解析器要么把「GitHub 视角的仓内链接」也一并改写（可能把本该指
//   GitHub 的仓内文件指错），要么漏判。显式映射把「哪些 hub 文档能对应到
//   哪个站内页」写成一张可核对的表：新增页面时改表即可，不依赖运行时猜。
//   **命中不了映射表的链接一律不改写**——照旧走 VitePress 原逻辑，死链门禁
//   继续对它有效（不新增白名单口子）。
//
// 映射三类：
//   1. hub 文档 → 站内页（docs-site/ 下有对应页）：改写成站内绝对路由；
//   2. hub 文档 → 仅 GitHub 有的文档：改写成 GitHub 永久链接（站内无此页，
//      指站内是死路，指 GitHub 才可达）；
//   3. 站内同页锚点等：不动。
//
// 用法（VitePress 官方 markdown.config 钩子注入 markdown-it 插件）：
//   markdown: { config(md) { md.use(rewriteHubLinks, hubLinkMap) } }
//
// 改写发生在 link_open 渲染前：只动 href 属性，不改可见文本与结构。

// hubLinkMap：hub 仓内相对链接 → 站内目标。
//   键是「相对 hub 仓 docs/ 目录」的写法（GitHub 视角），值是站内目标：
//     - 以 / 开头 = 站内绝对路由（VitePress 路由，cleanUrls 关闭时自动补 .html）
//     - 以 https 开头 = 外部永久链接（GitHub blob）
//   取值来源：站内实存页清单（docs-site/guide/*.md、docs-site/reference/*.md）。
export const hubLinkMap = {
  // —— 类别 1：hub 文档 → 站内页 ——
  '../docs-site/guide/error-codes.md': '/guide/error-codes',
  '../docs-site/guide/pigeonbeam.md': '/guide/pigeonbeam',
  // docs/DEPLOY-COMPOSE.md 链到同目录的 ENVIRONMENT_VARIABLES.md：
  //   站内的对应页是 guide/environment.md（它 include 了同一份真相源）。
  'ENVIRONMENT_VARIABLES.md': '/guide/environment',
  // docs/API-UPLOAD-INTEGRATION.md 链到同目录的 API-TOKENS.md：
  //   站内对应页是 reference/api-tokens.md。
  'API-TOKENS.md': '/reference/api-tokens',

  // —— 类别 2：hub 文档 → 仅 GitHub 有（站内无对应页）——
  //   API-UPLOAD-INTEGRATION.md 是仓库内真相源文档，未渲染为站内页；
  //   站内没有它，指站内是死路 ⇒ 指 GitHub 永久链接。
  'API-UPLOAD-INTEGRATION.md':
    'https://github.com/pigeonbox/pigeonbox/blob/main/docs/API-UPLOAD-INTEGRATION.md',
  //   仓根 README 是仓门面（角色速查），站内无对应页 ⇒ 指 GitHub。
  '../README.md': 'https://github.com/pigeonbox/pigeonbox#readme',
}

// rewriteHubLinks 是 markdown-it 插件：按映射表改写链接 href。
//
// 实现要点：
//   - 挂在 link_open 的渲染规则上，只改 href 属性；
//   - 跳过绝对 URL、协议相对 URL、纯锚点（这些不是「仓内相对链接」）；
//   - 带查询串/锚点的链接只换路径部分，保留 ?query 与 #hash；
//   - 命中不了映射表 = 原样保留（死链门禁继续对它有效）。
export function rewriteHubLinks(md, map) {
  const original = md.renderer.rules.link_open
  md.renderer.rules.link_open = (tokens, idx, options, env, self) => {
    const token = tokens[idx]
    const hrefIdx = token.attrIndex('href')
    if (hrefIdx >= 0) {
      const href = token.attrs[hrefIdx][1]
      const rewritten = rewriteHref(href, map)
      if (rewritten !== null) token.attrs[hrefIdx][1] = rewritten
    }
    return original
      ? original(tokens, idx, options, env, self)
      : self.renderToken(tokens, idx, options)
  }
}

// rewriteHref 返回改写后的 href；null 表示「不改写」。
export function rewriteHref(href, map) {
  if (typeof href !== 'string' || href === '') return null
  // 外部链接（http/https/mailto 等）、协议相对（//）、纯锚点：一律不动。
  if (/^[a-z][a-z0-9+.-]*:/i.test(href) || href.startsWith('//') || href.startsWith('#')) {
    return null
  }
  // 拆出 ?query 与 #hash，只换路径部分。
  const hashIdx = href.indexOf('#')
  const queryIdx = href.indexOf('?')
  let cut = href.length
  if (hashIdx >= 0) cut = Math.min(cut, hashIdx)
  if (queryIdx >= 0) cut = Math.min(cut, queryIdx)
  const path = href.slice(0, cut)
  const suffix = href.slice(cut)

  const target = map[path]
  if (target === undefined) return null
  return target + suffix
}
