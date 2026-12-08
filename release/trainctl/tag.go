package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// cmdTag 在 bump PR 全合并后按依赖序推 tag,并把 state 推进到 tagged。
// 机器人是真账号:推 tag 产生正常 push 事件,各仓既有 Release 流水线自然触发
// ——v1 的 dispatch 兜底与 tagger 的「train: 前缀」门禁由此失去存在必要。
func cmdTag(env *Env) {
	tf := mustTrain(env)
	state := tf.Get("state")
	if isTerminalState(state) {
		die("列车 %s 已 %s,不可再推 tag", tf.Get("train"), state)
	}
	if open := listOpenBumpPRs(env, tf.Get("train")); len(open) > 0 {
		die("bump PR 未全合并(advance 会在 checks 绿后自动合并):\n  %s", strings.Join(open, "\n  "))
	}
	runTag(env, tf)
}

type tagTarget struct {
	repo     string
	tag      string
	version  string // 期望的 VERSION 内容(空=跳过断言)
	manifest bool   // fnos:额外断言 fpk manifest version
	gomodPin string // server:断言 go.mod 钉的 core 版本(空=跳过断言)
}

func runTag(env *Env, tf *TrainFile) {
	train := tf.Get("train")
	serverV := tf.Get("images.server")
	fmt.Printf("══ tag 阶段 v%s\n", train)

	targets := []tagTarget{
		{repo: "frontend", tag: tf.Get("frontend.tag"), version: tf.Get("images.frontend")},
		// server 无 VERSION 文件,改以 go.mod 的 core 钉版做双写断言（本列车
		// lib.core 变更时,未合并 bump PR 的 main 上钉版必然还是旧值——裸奔检测）
		{repo: "server", tag: "v" + serverV, gomodPin: tf.Get("lib.core")},
		{repo: "fnos", tag: tf.Get("terminal.fnos.tag"), version: tf.Get("terminal.fnos.version"), manifest: true},
		{repo: "openwrt", tag: tf.Get("terminal.openwrt.tag"), version: tf.Get("terminal.openwrt.version")},
		{repo: "qnap", tag: tf.Get("terminal.qnap.tag"), version: tf.Get("terminal.qnap.version")},
		{repo: "desktop", tag: tf.Get("terminal.desktop.tag"), version: tf.Get("terminal.desktop.version")},
	}
	for _, p := range platforms {
		targets = append(targets, tagTarget{repo: p, tag: tf.Get("terminal." + p + ".tag"), version: tf.Get("terminal." + p + ".version")})
	}

	// 打 tag 前 CI 门禁(spec §4.1 落点 3a):只查将要新建的 tag,**并行**等待
	// ——单轮询共享时钟,净增 ≤ 一轮 CI;任一红 ⇒ 哨兵 + die(零 tag 推出)。
	if reqs, err := newTagGateReqs(targets,
		func(r, tg string) bool { return env.TagExists(r, tg) },
		remoteHeadSha,
	); err != nil {
		die("CI 门禁预检失败(取默认分支头):%v", err)
	} else if len(reqs) > 0 {
		if err := waitAllCIGreen(reqs); err != nil {
			reportStalledIssue(train, []string{"打 tag 前 CI 门禁:" + firstLine(err.Error())})
			die("%v", err)
		}
	}

	for i, t := range targets {
		if t.tag == "" {
			die("%s 缺 tag 声明(train.yaml)", t.repo)
		}
		if env.TagExists(t.repo, t.tag) {
			// 已存在的 tag 不再「整段跳过」：按 **tag 自己的提交**复核版本双写
			// （见 assertTagTarget 注释）。漂移一律响亮失败，不再静默放行。
			dir := env.MustRepoDir(t.repo)
			if _, err := Git(dir, "fetch", "-q", "--tags", "origin"); err != nil {
				die("%s fetch 失败: %v", t.repo, err)
			}
			sha, err := Git(dir, "rev-parse", "refs/tags/"+t.tag+"^{commit}")
			if err != nil {
				die("%s 解析 tag %s 指向失败: %v", t.repo, t.tag, err)
			}
			assertTagTarget(dir, sha, t, defBranch(t.repo))
			okf("%s %s 已存在且版本断言通过,跳过", t.repo, t.tag)
		} else {
			pushTag(env, t)
		}
		// frontend tag 可见后 server 才能打(server Release 构建 frontend 镜像要检出同号 tag)
		if i == 0 {
			waitTagVisible(env, t.repo, t.tag, 3*time.Minute)
		}
		// server tag 可见后**各终端仓**才能打（2026-11-01 实录）：
		// 三个原生包端（fnOS/openwrt/qnap）的打包会**从 server 同号 tag 的源码**
		// 编译随包 pb CLI ⇒ server 的 tag 必须先可见，否则它们的 CI 检出源码失败
		// ⇒ pb 静默降级（包内无 pb）⇒ 门禁红。
		// ⇒ 与 frontend→server 同款：**前一个 tag 可见后再打下一个**。
		if i == 1 {
			waitTagVisible(env, t.repo, t.tag, 3*time.Minute)
		}
	}

	// charts 不在此提交:chart 一旦发版就指向列车镜像,镜像未就位时会发布
	// 「钉空气」的 chart 版本(install 即 ImagePullBackOff 窗口)。移交 advance:
	// 镜像在位后再直提 Chart.yaml(1.20.0 首航复盘改进)。

	// state → tagged(提交进 hub main)
	tf.SetState("tagged")
	if err := tf.Save(); err != nil {
		die("写 train.yaml 失败: %v", err)
	}
	commitHubTrainFile(env, tf, "train: v"+train+" components tagged")
	okf("state=tagged 已提交;等组件 Release 回挂(回调/sweep 唤醒 advance 收尾)")
}

// assertTagTarget 对**某个具体提交**做版本双写断言（VERSION / fnos manifest /
// server 的 core 钉版）。
//
// ⚠️ 抽出来是为了「已存在的 tag 也要校验」（2026-11-06 P1）：此前整个断言块
// 长在 pushTag 内部，而调用点是「TagExists 命中就 okf 跳过、否则才 pushTag」
// ⇒ **已存在的 tag 一律不做任何校验**。重跑列车（或某仓手改过 VERSION / bump
// PR 被回滚）时，产物与列车号对不上却一路绿灯。
// ⇒ 现在两种情形都断言，只是校验对象不同：新 tag 校验 origin/<默认分支> 的
// 待打提交，已存在的 tag 校验 **tag 自己的提交**（比校验 main 更准——main 可能
// 已被下一趟列车推进，拿它校验旧 tag 会误报）。
func assertTagTarget(dir, sha string, t tagTarget, def string) {
	if t.version != "" {
		got, err := Git(dir, "show", sha+":VERSION")
		if err != nil {
			die("%s@%s 无 VERSION 文件,拒绝打 tag: %v", t.repo, shaShort(sha), err)
		}
		if strings.TrimSpace(got) != t.version {
			die("%s VERSION=%s ≠ 列车期望 %s——发版走 trainctl bump,勿手改", t.repo, strings.TrimSpace(got), t.version)
		}
	}
	if t.manifest {
		mani, err := Git(dir, "show", sha+":fnos/manifest")
		if err == nil && manifestVersion(mani) != t.version {
			die("fnos manifest version=%s ≠ VERSION %s——双写不一致,拒绝打 tag", manifestVersion(mani), t.version)
		}
	}
	if t.gomodPin != "" && !serverCorePinOK(mustGomod(dir, sha), t.gomodPin) {
		die("%s go.mod 未钉 core %s——bump PR 未合并到 %s(裸奔 tag 拦截,1.24.0/1.24.1 同型事故),先合并 PR 再 advance",
			t.repo, t.gomodPin, def)
	}
}

// pushTag 在 origin/<默认分支> 的当前提交上打 tag 并推送;推送前做双写断言
// (v1 tagger 守卫前移:VERSION/manifest 与列车号不一致即拒绝,防手改版发布)。
func pushTag(env *Env, t tagTarget) {
	dir := env.MustRepoDir(t.repo)
	def := defBranch(t.repo)
	if _, err := Git(dir, "fetch", "-q", "--tags", "origin"); err != nil {
		die("%s fetch 失败: %v", t.repo, err)
	}
	sha, err := Git(dir, "rev-parse", "origin/"+def)
	if err != nil {
		die("%s 解析 origin/%s 失败: %v", t.repo, def, err)
	}
	// 精确复核(spec §4.1 落点 3b):pre-pass 用 API 读的头可能已移动,这里对
	// **真正要打的提交**再过同一判据(已绿 ⇒ 一次 API 调用即过,不增时延)。
	if err := cigGate(t.repo, sha); err != nil {
		die("%s 打 tag 前 CI 门禁未过:%v", t.repo, err)
	}
	assertTagTarget(dir, sha, t, def)
	// 本地同名 tag 若存在必须指向同一提交(否则环境陈旧,响亮失败)
	if local, err := Git(dir, "rev-parse", "-q", "--verify", "refs/tags/"+t.tag+"^{commit}"); err == nil {
		if local != sha {
			die("%s 本地已有 tag %s 指向 %s ≠ origin/%s(%s),删除本地 tag 后重跑", t.repo, t.tag, shaShort(local), def, shaShort(sha))
		}
	} else if _, err := Git(dir, "tag", t.tag, sha); err != nil {
		die("%s 打 tag %s 失败: %v", t.repo, t.tag, err)
	}
	if _, err := Git(dir, "push", "-q", "origin", "refs/tags/"+t.tag); err != nil {
		die("%s 推 tag %s 失败(检查凭据对 %s 的写权限): %v", t.repo, t.tag, t.repo, err)
	}
	// push 静默失败=孤儿 tag 事故根因之一——推完立即远端回读确认
	if !env.TagExists(t.repo, t.tag) {
		die("%s tag %s push 后远端不可见(静默失败?),人工核查", t.repo, t.tag)
	}
	okf("%s tag %s → %s@%s(Release 将由 push 事件触发)", t.repo, t.tag, def, shaShort(sha))
}

// newTagGateReqs 从 tag 目标里挑出将要**新建**的 tag(exists 命中的跳过——
// 重跑/接力语义不变),并解析各自默认分支头。shaFn 注入以便离线单测。
func newTagGateReqs(targets []tagTarget, exists func(repo, tag string) bool, shaFn func(repo string) (string, error)) ([]ciReq, error) {
	var reqs []ciReq
	for _, t := range targets {
		if t.tag == "" || exists(t.repo, t.tag) {
			continue
		}
		sha, err := shaFn(t.repo)
		if err != nil {
			return nil, fmt.Errorf("%s 取默认分支头失败: %w", t.repo, err)
		}
		reqs = append(reqs, ciReq{repo: t.repo, sha: sha})
	}
	return reqs, nil
}

// remoteHeadSha 经 GitHub API 取默认分支头(不依赖本地检出;preflight 与
// runTag 预检共用)。
func remoteHeadSha(repo string) (string, error) {
	out, err := ghRunner("api", "repos/"+ghOrg+"/"+repo+"/commits/"+defBranch(repo), "--jq", ".sha")
	if err != nil {
		return "", err
	}
	sha := strings.TrimSpace(out)
	if sha == "" {
		return "", fmt.Errorf("%s API 返回空 sha", repo)
	}
	return sha, nil
}

// waitTagVisible 轮询远端 tag 可见性(server Release 会检出 frontend 同号 tag,
// 秒级等待即可;取代 v1 server release.yml 里的 20 分钟忙等)。
func waitTagVisible(env *Env, repo, tag string, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if env.TagExists(repo, tag) {
			return
		}
		time.Sleep(5 * time.Second)
	}
	warnf("%s tag %s %v 内未远端可见(server Release 自带等待+硬断言兜底)", repo, tag, timeout)
}

// commitCharts 把 charts 纳入列车:直接提交 Chart.yaml(version=charts.chart,
// appVersion=charts.app)到 charts main,既有 chart-releaser(push main 触发)发版。
// 取代 v1 的 server→dispatch→sync-appversion 后到链。
func commitCharts(env *Env, tf *TrainFile) {
	if _, ok := env.RepoDir("charts"); !ok {
		warnf("charts 检出缺失,跳过(advance 会以 Chart.yaml 实况核对,sweep 兜底)")
		return
	}
	wantVer := tf.Get("charts.chart")
	wantApp := tf.Get("charts.app")
	// chart 版本**跟产品号同号**(2026-11-17 用户裁定)⇒ 版本号不再是 charts 仓的
	// 独立计数器,而是「本趟车期望的 chart 版本」的投影(= 产品号)。
	// 提交前先对齐实况(三条守卫):
	//   · 同名 release 已发布且承载本趟 app ⇒ 复用(幂等,不重复发);
	//   · 同名 release 已发布但装的是别的车 ⇒ 响亮失败(已发不重切);
	//   · charts main 的版本高于产品号 ⇒ 响亮失败(写回会把版本号改小)。
	productVer := tf.Get("train")
	real, err := resolveChartReality(env)
	if err != nil {
		die("charts 实况读取失败: %v", err)
	}
	relExists, relApp, rerr := chartReleaseStateAt(env, productVer)
	if rerr != nil {
		die("读已发布 chart release 失败: %v", rerr)
	}
	plan, derr := planChartVersion(real, productVer, wantApp, relExists, relApp)
	if derr != nil {
		die("chart 版本决策失败: %v", derr)
	}
	if plan.Reuse {
		if plan.Version != wantVer {
			if serr := syncChartPins(env, plan.Version, wantApp, productVer); serr != nil {
				die("同步 chart 钉版失败: %v", serr)
			}
		}
		okf("chart release %s%s 已承载 app %s(复用,不重复发)", chartReleaseTagPrefix, plan.Version, wantApp)
		return
	}
	if plan.Version != wantVer {
		warnf("train.yaml 的 charts.chart=%s ≠ 本趟产品号 %s ⇒ 改用 %s 并同步钉版",
			wantVer, plan.Version, plan.Version)
		if serr := syncChartPins(env, plan.Version, wantApp, productVer); serr != nil {
			die("同步 chart 钉版失败: %v", serr)
		}
	}
	wantVer = plan.Version
	pushed, perr := pushChartVersion(env, wantVer, wantApp, tf.Get("train"))
	if perr != nil {
		die("charts 提交失败: %v", perr)
	}
	if !pushed {
		okf("charts Chart.yaml 已对齐(version %s / appVersion %s),跳过", wantVer, wantApp)
		return
	}
	okf("charts Chart.yaml → version %s / appVersion %s 已推 main(chart-releaser 接管)", wantVer, wantApp)
}

// ensureHubFfAligned 保证 hub 本地 main 与 origin/main 对齐(分歧先自动恢复)。
//
// 分歧时**先自动尝试一次 git pull --ff-only**:本地只落后(列车推进期间最常见
// 的形态——别的推进先落了 main)时可自愈,不必让人手动处理;只有自动恢复失败
// (本地有未推送提交 / 本地改动挡路——绝不丢弃本地改动)或恢复后仍分歧才报错,
// 错误信息保留原报文「先 pull --ff-only」+ 自动恢复失败原因。
//
// (2026-11-13 收口:本地 run 逃生门此前在这里直接 die——这条检查点在 advance
// 的 state 推进路径上,本地跑车几乎必撞;能自动恢复的事不该要人工。)
func ensureHubFfAligned(dir string) error {
	// fetch 自含(不依赖调用方先拉):检查点函数自带判据保鲜,
	// 否则「调用方忘了 fetch ⇒ 拿陈旧 origin/main 判『无分歧』⇒ 恢复被静默跳过」。
	if _, err := Git(dir, "fetch", "-q", "origin", "main"); err != nil {
		return fmt.Errorf("hub fetch 失败: %v", err)
	}
	n, err := Git(dir, "rev-list", "--count", "main...origin/main")
	if err != nil {
		return fmt.Errorf("hub 本地与远端分歧核实失败(先 pull --ff-only): %v", err)
	}
	if n == "0" {
		return nil
	}
	if _, perr := Git(dir, "pull", "-q", "--ff-only", "origin", "main"); perr != nil {
		return fmt.Errorf("hub 本地与远端分歧(%s),先 pull --ff-only(自动 ff-only 恢复失败: %v)", n, perr)
	}
	if n2, _ := Git(dir, "rev-list", "--count", "main...origin/main"); n2 != "0" {
		return fmt.Errorf("hub 本地与远端分歧(%s),先 pull --ff-only(自动 ff-only 恢复后仍分歧 %s——本地有未推送提交,需人工处理)", n, n2)
	}
	fmt.Printf("  ↑ hub 本地与远端分歧(%s)已自动 ff-only 拉齐\n", n)
	return nil
}

// commitHubTrainFile 提交 hub 的 train.yaml(state 推进)并推 origin main。
func commitHubTrainFile(env *Env, tf *TrainFile, msg string) {
	dir := env.Root
	br, _ := Git(dir, "rev-parse", "--abbrev-ref", "HEAD")
	if br != "main" {
		die("hub 当前在 %s 分支,推进 state 须在 main(先 checkout main)", br)
	}
	if err := ensureHubFfAligned(dir); err != nil {
		die("%v", err)
	}
	// 状态推进同步再生成 manifest(pigeonbox#363):tag 阶段组件 tag 刚推齐、
	// finalize 阶段全齐 ⇒ commit 完整收录;best-effort(ls-remote 失败 ⇒
	// commit 留空,section12 只告警不阻断状态推进)。
	refreshManifest(env, tf)
	addPaths := []string{trainFileRel}
	if _, err := os.Stat(filepath.Join(dir, manifestRel)); err == nil {
		addPaths = append(addPaths, manifestRel)
	}
	if _, err := Git(dir, append([]string{"add"}, addPaths...)...); err != nil {
		die("hub add 失败: %v", err)
	}
	if GitOK(dir, "diff", "--cached", "--quiet") {
		okf("train.yaml/manifest 无变化,跳过提交")
		return
	}
	if _, err := Git(dir, "commit", "-qm", msg); err != nil {
		die("hub commit 失败: %v", err)
	}
	if _, err := Git(dir, "push", "-q", "origin", "main"); err != nil {
		die("hub push 失败(检查凭据): %v", err)
	}
	okf("hub main ← %s", msg)
}

func replaceYamlTopKey(content, prefix, val string) string {
	lines := splitLines(content)
	for i, ln := range lines {
		if strings.HasPrefix(ln, prefix) {
			quoted := val
			if prefix == "version:" {
				quoted = `"` + val + `"` // Chart.yaml 惯例 version 带引号
			}
			lines[i] = prefix + " " + quoted
			return strings.Join(lines, "\n") + "\n"
		}
	}
	return content
}

func shaShort(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}

// mustGomod 读取指定提交的 go.mod 内容（裸奔检测用）。
func mustGomod(dir, sha string) string {
	got, err := Git(dir, "show", sha+":go.mod")
	if err != nil {
		die("%s 无 go.mod: %v", dir, err)
	}
	return got
}

// serverCorePinOK 断言 go.mod 钉了指定版本的 core（train.yaml lib.core 同值）。
// 精确匹配版本号本身，不做「包含」——子串匹配会把预发布版放行
// （pin=v0.26.0 时，"github.com/pigeonbox/core v0.26.0-rc1" 也含该子串）。
func serverCorePinOK(gomod, pin string) bool {
	for _, line := range strings.Split(gomod, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "github.com/pigeonbox/core ") {
			continue
		}
		ver := strings.TrimSpace(strings.TrimPrefix(line, "github.com/pigeonbox/core "))
		// 去掉行尾注释（go.mod 允许 `v0.26.0 // indirect`）
		if i := strings.Index(ver, "//"); i >= 0 {
			ver = strings.TrimSpace(ver[:i])
		}
		if ver == pin {
			return true
		}
	}
	return false
}
