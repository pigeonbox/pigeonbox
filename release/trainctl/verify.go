package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// cmdVerify 是 v1 release-train.sh verify 十一节的等价移植(语义逐条对齐,
// 输出风格一致以便对拍)。返回进程退出码。
func cmdVerify(env *Env, ci bool) int {
	tf, err := LoadTrainFile(env)
	if err != nil {
		failf("%v", err)
		return 1
	}
	v := &verifier{env: env, tf: tf, ci: ci, state: tf.Get("state")}
	train := tf.Get("train")
	if train == "" {
		failf("train.yaml 解析失败(缺 train)")
		return 1
	}
	if v.state == "abandoned" {
		headf("══ PigeonBox 发布列车对账 train=%s state=abandoned", train)
		warnf("列车 %s 已弃车(state=abandoned)——跳过对未发货弃车版本的强对账,待下一趟新列车 bump 接管后恢复全量对账", train)
		return 0
	}

	// 列车进行中探测:任一仓存在**未合并的 train/* bump PR** ⇒ 主分支版本面
	// 必然落后于 train.yaml(中间态),主分支对账项降级告警;全合并后自动恢复严格。
	//
	// ⚠️ **必须找「任何车次」的 train/* PR**，不能只找 `train/<train.yaml 的车次>`
	// （2026-10-31 实测的假红）：Train Verify 在 PR 上跑时，checkout 到的是
	// 「PR 的 merge commit」⇒ hub 的 train.yaml 可能**还没合这趟车的 bump**
	// ⇒ 读到的车次是**上一趟** ⇒ 只找 `train/<上一趟>` ⇒ **一个都找不到**
	// ⇒ 判定「不在途」⇒ 严格判 ⇒ 而此时组件仓的 bump PR 早已合并、
	// 组件仓 main 已是新车次 ⇒ **拿旧车次比新车次 ⇒ 报一堆假漂移**
	// ⇒ **无关 PR 被红**（实测 pigeonbox#224 被红：期望 4.6.4、实得 4.6.5）。
	// ⇒ 正确口径：**任何开着的 train/* PR** 都说明有车正在开 ⇒ 降级告警。
	for _, repo := range inFlightRepos {
		out, err := Gh("pr", "list", "-R", ghOrg+"/"+repo, "--state", "open",
			"--json", "headRefName", "--jq", "[.[].headRefName]")
		var heads []string
		if err != nil || json.Unmarshal([]byte(strings.TrimSpace(out)), &heads) != nil {
			continue
		}
		if anyTrainBumpPR(heads) {
			v.inFlight = true
			break
		}
	}

	ciMark := ""
	if ci {
		ciMark = "(ci)"
	}
	flightMark := ""
	if v.inFlight {
		flightMark = " [列车进行中:主分支对账降级为告警]"
	}
	headf("══ PigeonBox 发布列车对账 train=%s state=%s %s%s", train, v.state, ciMark, flightMark)

	v.checkoutFreshness()
	v.section1Tags()
	v.section1bLibMarkerAhead()
	v.section2Charts()
	v.section3HubPins()
	v.section4NAS()
	v.section5GoModPins()
	v.section6Terminals()
	v.section7VersionFiles()
	v.section8FrontendContracts()
	v.section8bContractsCopies()
	v.section8bFrontendVersionMeta()
	v.section9DocsMatrix()
	v.section9bReadmeVersionTable()
	v.section10HubLatest()
	v.section11TagAnchoring()
	v.section12ReleaseManifest()

	headf("══ 结果: %d 处不一致, %d 处判据不可用, %d 处告警, %d 处待 bump(L-B)", v.fails, v.unavails, v.warns, v.pendingBumps)
	if code := verifyExitCode(v.fails, v.unavails); code != 0 {
		if v.fails > 0 {
			fmt.Println("✗ 对账失败——以上 ✗ 项即为「版本不统一」清单")
		} else {
			fmt.Println("✗ 对账未完成——判据不可用项即为「未核对」清单(≠通过;修链路/网络后复核)")
		}
		return code
	}
	if v.pendingBumps > 0 {
		fmt.Printf("✓ 对账通过(含 %d 处 L-B 待 bump:main 消费已发布更高库线版本,下趟列车 bump 抬齐即可)\n", v.pendingBumps)
	} else {
		fmt.Println("✓ 对账通过")
	}
	return 0
}

type verifier struct {
	env          *Env
	tf           *TrainFile
	ci           bool
	state        string
	inFlight     bool
	fails        int // 真漂移:判据读到了,但值不一致
	unavails     int // 判据不可用:拉取/读取失败 ⇒ 未核对(≠通过,也≠漂移)
	warns        int
	pendingBumps int // L-B 待 bump:main 消费已发布的更高库线版本(正常向前开发,exit 0)
}

func (v *verifier) ok(format string, a ...any)   { okf(format, a...) }
func (v *verifier) warn(format string, a ...any) { warnf(format, a...) }
func (v *verifier) fail(format string, a ...any) { failf(format, a...); v.fails++ }
func (v *verifier) warnCount(format string, a ...any) {
	warnf(format, a...)
	v.warns++
}

// softFail 主分支对账项专用:列车进行中 → 告警(等 bump PR 合并),否则硬失败。
func (v *verifier) softFail(format string, a ...any) {
	msg := fmt.Sprintf(format, a...)
	if v.inFlight {
		v.warnCount("列车进行中·%s(等 bump PR 合并)", msg)
	} else {
		failf("%s", msg)
		v.fails++
	}
}

// pendingBump 记一处「L-B 待 bump」:main 消费了**已发布**的更高库线版本,
// 属正常向前开发,不是发布不一致(pigeonbox#363:单层对账把这类正常态误报成
// failure ⇒ 告警疲劳)⇒ 不计入 fails(退出码仍 0),但亮出机器可识别标记
// DRIFT_PENDING_BUMP 供哨兵/CI 消费。两层判据的 L-B 层结论。
func (v *verifier) pendingBump(format string, a ...any) {
	msg := fmt.Sprintf(format, a...)
	fmt.Printf("  ⚠ DRIFT_PENDING_BUMP: %s\n", msg)
	v.pendingBumps++
}

// pendingBumpVerdict 判定「main 消费已发布的更高库线版本」(L-B 待 bump)。
// 仅当三条全满足才为 true:①want 非空(train.yaml 有钉版可比,空=kit 退役等无从比);
// ②found 是可解析 semver 且**严格高于** want;③该更高版本 tag **已发布**(TagExists)。
// 任一不满足 ⇒ false,交由调用方按真不一致/未发布判 fail(exit 1)。
func (v *verifier) pendingBumpVerdict(repo, found, wantNoV string) bool {
	if repo == "" || found == "" || wantNoV == "" {
		return false
	}
	if _, ok := parseSemver(found); !ok {
		return false
	}
	if compareSemver(found, wantNoV) <= 0 {
		return false
	}
	return v.env.TagExists(repo, "v"+found)
}

// failUnavailable 记一处「判据不可用」(拉取/读取失败 = 本次没核对,≠ 通过,
// 也 ≠ 真漂移)。与 fail(值不一致)分开计数、分开退出码(verifyExitCode)——
// pigeonbox#326:「三个仓的钉版一条没查」也返回 0 = 判据不可用被静默放行。
// 不做 inFlight 降级:「列车进行中」降级的是主分支版本中间态,不是读不到判据。
func (v *verifier) failUnavailable(format string, a ...any) {
	fmt.Printf("  ✗ [判据不可用] "+format+"\n", a...)
	v.unavails++
}

// verifyExitCode 把对账结论映射为进程退出码,显式区分「真漂移」与「判据不可用」:
//
//	0 = 通过(告警不阻断,口径同旧)
//	1 = 真漂移(有值不一致 ⇒ 修版本)
//	2 = 判据不可用(无漂移但有未核对项 ⇒ 修链路/重试后复核)
//
// 2 与 freshness.go 产物新鲜度守卫的退出码同族:「结果不可信/没核对完」
// ≠「核对通过」,CI 据此区分「修版本」与「重试」。
func verifyExitCode(drifts, unavails int) int {
	switch {
	case drifts > 0:
		return 1
	case unavails > 0:
		return 2
	}
	return 0
}

// tagchk draft 列车 tag 未打全属正常 → 缺 tag 只告警;tagged/shipped 缺 tag 即失败。
func (v *verifier) tagchk(repo, tag, desc string) {
	if v.env.TagExists(repo, tag) {
		v.ok("%s %s", desc, tag)
	} else if v.state == "draft" {
		v.warnCount("%s 缺 tag %s(draft 期)", desc, tag)
	} else {
		v.fail("%s 缺 tag %s", desc, tag)
	}
}

var rePin = regexp.MustCompile(`github\.com/pigeonbox/(\S+) v([^\s]+)`)

// pinchk 校验 go.mod 内容中 module 的钉版。
func (v *verifier) pinchk(gomod, module, want, desc string, soft bool) {
	wantNoV := strings.TrimPrefix(want, "v")
	found := ""
	foundRepo := ""
	for _, m := range rePin.FindAllStringSubmatch(gomod, -1) {
		if m[1] == module || strings.HasPrefix(m[1], module+"/") {
			found = m[2]
			// repo 名取模块路径首段(供 TagExists 判「更高版本是否已发布」);
			// 顶层库线钉版 m[1] 本就是 repo 名,子模块(core/gen)才需截断。
			foundRepo = m[1]
			if i := strings.Index(foundRepo, "/"); i >= 0 {
				foundRepo = foundRepo[:i]
			}
			break
		}
	}
	if found == wantNoV {
		v.ok("%s = %s", desc, want)
		return
	}
	if soft && v.inFlight {
		v.warnCount("列车进行中·%s 期望 %s", desc, want)
		return
	}
	// L-B(main 开发态,soft=true):消费**已发布**的更高库线版本 ⇒ 待 bump,
	// 不是发布不一致(pigeonbox#363 两层判据)⇒ 输出 DRIFT_PENDING_BUMP 且 exit 0。
	if soft && v.pendingBumpVerdict(foundRepo, found, wantNoV) {
		v.pendingBump("%s 期望 %s(实得 %s,已发布)——main 待 bump", desc, want, found)
		return
	}
	// L-A 快照矛盾(soft=false)/ L-B 真不一致或消费未发布版本 ⇒ 判红(exit 1)。
	v.fail("%s 期望 %s(实得 %s)", desc, want, orNone(found))
}

func orNone(s string) string {
	if s == "" {
		return "无"
	}
	return s
}

// checkoutFreshness 检出新鲜度守卫(版本幽灵根治)。只 fetch 不动工作区。
//
// 落后是否致命,取决于**verify 到底读不读本地工作树**(pigeonbox#326 的修法口径):
//
//   - hub 自身:section3/9/9b 读的是**工作树文件**(deploy/nas 模板、docs、
//     README)⇒ 检出落后 = 判据直接取自陈旧内容 ⇒ 落后即「判据不可用」。
//     流程内不会假红:advance/run 每轮 waitStep 都先 syncHubMain ff 拉齐 hub。
//   - 组件仓:判据一律读 fetch 后的远端真值(Raw 读 FETCH_HEAD、sync.sh 读远端),
//     本地工作树不参与判定 ⇒ 落后只告警。⚠️ 不能升级为失败:列车流程里本地
//     检出**必然**落后——bump PR 在 GitHub 侧 squash 合并、restoreBranches 切回
//     默认分支后不 pull,改钉版续跑一次再 +1(4.0.7 实录)⇒ 一升级,每趟车
//     终验恒红、列车死锁。issue#326 建议 3 的「陈旧不得静默通过」落在实处:
//     判据不读陈旧内容(上面两条路径),而不是惩罚本地检出落后。
func (v *verifier) checkoutFreshness() {
	v.checkoutFreshOne(".", true)
	for _, d := range []string{"frontend", "fnos", "openwrt", "qnap", "synology", "ugreen", "terramaster", "p2p", "contracts", "core", "kit", "desktop", "charts"} {
		v.checkoutFreshOne(d, false)
	}
}

// checkoutFreshOne 核实单仓检出新鲜度;behindIsFatal 决定「落后」判红还是告警。
func (v *verifier) checkoutFreshOne(name string, behindIsFatal bool) {
	dir, ok := v.env.RepoDir(name)
	if !ok {
		return
	}
	if _, ferr := Git(dir, "fetch", "-q", "--tags", "origin"); ferr != nil {
		// fetch 失败 ⇒ 新鲜度无从核实 = 判据不可用(pigeonbox#326:旧口径
		// `_, _ =` 吞掉 ⇒ rev-list 读旧 origin/<br> ⇒ 恒判「不落后」⇒ 静默绿)。
		v.failUnavailable("%s fetch 失败——检出新鲜度无从核实", name)
		return
	}
	br, err := Git(dir, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil || br == "?" || br == "HEAD" {
		return
	}
	if v.ci {
		// CI:检出 = 本次被验证的那次提交(事件 SHA)⇒ 不拿会移动的 origin/<br>
		// 当基准(那是竞态:列车发车时主线接连前进)。口径见 ciCheckoutSubject。
		v.ciCheckoutSubject(dir, name, br)
		return
	}
	bv := checkBehind(dir, br)
	if bv.err != nil {
		// 读不到 ≠ 一致 ⇒ 判据不可用(pigeonbox#326 口径)。
		v.failUnavailable("%s 检出新鲜度核实失败(%v)", name, bv.err)
		return
	}
	if !bv.behind {
		return
	}
	if !bv.countKnown {
		// 浅克隆 ⇒ 提交数**不可核实**(旧口径那个数字是假的)⇒ 绝不用假数字判红。
		if behindIsFatal {
			v.failUnavailable("%s 本地检出落后 origin/%s(提交数不可核实:浅克隆)——工作树判据陈旧,结果不可信(先 git -C %s pull --ff-only;浅克隆请 git fetch --unshallow)", name, br, name)
			return
		}
		v.warnCount("%s 本地检出落后 origin/%s(提交数不可核实:浅克隆)——判据读远端引用不受影响,建议 git -C %s pull --ff-only", name, br, name)
		return
	}
	if behindIsFatal {
		v.failUnavailable("%s 本地检出落后 origin/%s %d 提交——工作树判据陈旧,结果不可信(先 git -C %s pull --ff-only)", name, br, bv.count, name)
		return
	}
	v.warnCount("%s 本地检出落后 origin/%s %d 提交——判据读远端引用不受影响,建议 git -C %s pull --ff-only", name, br, bv.count, name)
}

func (v *verifier) section1Tags() {
	headf("── 1. 库线/服务线 tag")
	v.tagchk("contracts", v.tf.Get("lib.contracts"), "contracts")
	v.tagchk("core", v.tf.Get("lib.core"), "core")
	// kit 已 deprecated 并入 oekit 矩阵(2026-10-16):台账摘除 lib.kit 即整体
	// 跳过 kit 对账(消费方零引用后,kit 无 tag 是终态而非缺失)
	if kitLedger := v.tf.Get("lib.kit"); kitLedger != "" {
		v.tagchk("kit", kitLedger, "kit")
	} else {
		v.ok("kit 已退役,台账无条目——跳过对账")
	}
	v.tagchk("p2p", v.tf.Get("lib.p2p"), "p2p")
	v.tagchk("frontend-core", v.tf.Get("lib.frontend-core"), "frontend-core")
	v.tagchk("server", "v"+v.tf.Get("images.server"), "server")
	if fe := v.tf.Get("frontend.tag"); fe != "" {
		v.tagchk("frontend", fe, "frontend")
	} else {
		v.warnCount("frontend 未打 tag(四处构建拉 main,不可复现;下一列车与 server 同号)")
	}
}

// section1bLibMarkerAhead 「仓内已升版、tag 未发」漂移检测(2026-11-13 收口)。
//
// contracts v0.24.0 挂 main 5 天无信号的根因:库线解析只跟**已发布** tag,
// 声明(tag 未发)的漂移无人察觉 ⇒ 这里判红并点名(两条出路:SET=<lib>=<v> 发车,
// 或先发 tag);读不到判据按 failUnavailable 口径(读不到 ≠ 不漂移 ≠ 不一致)。
// 语义边界与实现见 marker.go。
func (v *verifier) section1bLibMarkerAhead() {
	headf("── 1b. 库线仓内版本声明 vs 最新已发布 tag(marker-ahead)")
	for _, iss := range checkMarkerAhead(v.env) {
		switch {
		case iss.unavail != nil:
			v.failUnavailable("%s marker-ahead 判据不可用: %v", iss.lr.repo, iss.unavail)
		case iss.ahead():
			v.fail("%s", iss.msg())
		default:
			v.ok("%s 声明 %s ≤ 最新 tag %s(无未发布漂移)", iss.lr.repo, iss.declared, iss.latest)
		}
	}
}

func (v *verifier) section2Charts() {
	headf("── 2. charts 对齐")
	cyaml, err := v.env.Raw("charts/main/charts/pigeonbox/Chart.yaml")
	if err != nil || strings.TrimSpace(cyaml) == "" {
		// 拉取失败=判据不可用(pigeonbox#326):不拿空内容继续比对——空值会
		// 再产生 2 条「漂移」,把「没核对」谎报成「核对不通过」。
		v.failUnavailable("charts Chart.yaml 拉取失败")
		return
	}
	wantChart := v.tf.Get("charts.chart")
	wantApp := v.tf.Get("charts.app")
	gotChart := yamlTopKey(cyaml, "version:")
	gotApp := yamlTopKey(cyaml, "appVersion:")
	// charts 的提交被**显式推迟**到 advance（镜像在位后才直提 Chart.yaml，
	// 否则 chart 发版会指向还不存在的镜像 ⇒ install 即 ImagePullBackOff）。
	// ⇒ tagged 态 charts **必然**还是上一车（2026-10-24 实录：3.3.24 的 tagged
	// 态 verify 报「chart version ≠ 2.0.72(实得 2.0.71)」假失败一次）⇒
	// 与「hub Latest」同一口径：**只有 shipped 态才强校验**，其余态告警。
	switch chartAlignVerdict(v.state, gotChart, wantChart) {
	case verdictOK:
		v.ok("chart version = %s", wantChart)
	case verdictFail:
		// L-B 待 bump(pigeonbox#363 两层口径同族):charts main 的 version
		// **严格高于** train.yaml ⇒ chart-only PR 自 bump version、push 即发布
		// (2026-11-14/15 charts#25/#26/#29 实录:main 已向前至 2.0.135)⇒ 属
		// 正常向前发版,不是发布不一致 ⇒ DRIFT_PENDING_BUMP 且 exit 0;
		// 严格更低/无法解析 ⇒ 真不一致(charts 没落地/回退)照旧判红。
		if compareSemver(gotChart, wantChart) > 0 {
			v.pendingBump("chart version 期望 %s(charts main 已向前至 %s,已发布)——待 bump",
				wantChart, gotChart)
		} else {
			v.fail("chart version ≠ %s(实得 %s)", wantChart, orNone(gotChart))
		}
	default:
		v.warnCount("chart version ≠ %s(%s 期,等镜像就位后 charts 落地;实得 %s)", wantChart, v.state, orNone(gotChart))
	}
	switch chartAlignVerdict(v.state, gotApp, wantApp) {
	case verdictOK:
		v.ok("chart appVersion = %s", wantApp)
	case verdictFail:
		v.fail("chart appVersion ≠ %s(实得 %s)", wantApp, orNone(gotApp))
	default:
		v.warnCount("chart appVersion ≠ %s(%s 期,等镜像就位后 charts 落地;实得 %s)", wantApp, v.state, orNone(gotApp))
	}
	if wantApp == "v"+v.tf.Get("images.server") {
		v.ok("appVersion 锁 server 镜像(%s)", wantApp)
	} else {
		v.fail("chart appVersion(%s) ≠ v%s", wantApp, v.tf.Get("images.server"))
	}
	// 发布的 chart 包必须真的在通道里且承载本趟 app(2026-11-17 实录:5.9.0 的
	// chart 版本被算成 2.0.133 ⇒ 撞名已发布 release ⇒ chart-releaser 零产出 ⇒
	// charts main 写着新版本、通道里却没有本趟的包 ⇒ 5.9.0 的 chart 装不上)。
	// 口径与上面「charts 对齐」一致:
	//   · 钉版**落后于** charts 已发布最高版本 ⇒ chart 侧已向前发版 ⇒ 待 bump(不阻断);
	//   · 钉版就是最新 ⇒ 包必须存在且包内 appVersion 对得上,否则 shipped 态判红。
	wantChartTag := chartReleaseTagPrefix + wantChart
	// ⚠ 「证据不足」只告警、不阻断(2026-11-17 实录):旧实现把「拿不到清单/包内
	// 内容」升格成 failUnavailable ⇒ 一次网络抖动就把 verify 打成 exit 2,
	// 而被它盖住的恰恰是「通道里没有本趟 chart 包」这类真判据。
	// 「未核对」≠「核对不通过」⇒ 走 warnCount,不进 fails/unavails。
	pubMax, perr := chartPublishedMax()
	if perr != nil {
		v.warnCount("取 charts 已发布 release 清单失败(%v)——本项未核对(不阻断)", perr)
		return
	}
	exists, xerr := chartReleaseExists(wantChart)
	if xerr != nil {
		v.warnCount("查 chart release %s 是否存在失败(%v)——本项未核对(不阻断)", wantChartTag, xerr)
		return
	}
	gotRel := ""
	evidenceKnown := true
	if exists {
		got, aerr := chartReleaseAppVersion(v.env, wantChart)
		if aerr != nil {
			evidenceKnown = false
			v.warnCount("读 chart release %s 的包内 Chart.yaml 失败(%v)——本项未核对(不阻断)", wantChartTag, aerr)
		} else {
			gotRel = got
		}
	}
	switch chartPackageVerdict(exists, gotRel, wantApp, wantChart, pubMax, evidenceKnown) {
	case "ok":
		v.ok("chart release %s 已发布(包内 appVersion=%s)", wantChartTag, gotRel)
	case "missing":
		if v.state == "shipped" {
			v.fail("chart release %s 不存在(通道里没有本趟 chart 包)", wantChartTag)
		} else {
			v.warnCount("chart release %s 未发布(等 chart-releaser)", wantChartTag)
		}
	case "mismatch":
		if v.state == "shipped" {
			v.fail("chart release %s 包内 appVersion=%s ≠ %s(通道里装的是别的车)", wantChartTag, orNone(gotRel), wantApp)
		} else {
			v.warnCount("chart release %s 包内 appVersion=%s ≠ %s", wantChartTag, orNone(gotRel), wantApp)
		}
	case "unknown":
		v.warnCount("chart release %s 本项未核对(证据不足,不阻断)", wantChartTag)
	default:
		v.warnCount("chart release %s 待 bump(charts 已向前发版;钉版 %s < 已发布最高 %s)",
			wantChartTag, wantChart, orNone(pubMax))
	}
}

// yamlTopKey 取首个以 prefix 开头的顶层行的值(去引号)。
func yamlTopKey(content, prefix string) string {
	for _, ln := range splitLines(content) {
		if strings.HasPrefix(ln, prefix) {
			return strings.Trim(strings.TrimSpace(strings.TrimPrefix(ln, prefix)), `"`)
		}
	}
	return ""
}

func (v *verifier) section3HubPins() {
	headf("── 3. hub 分发面钉版")
	pin := v.tf.Get("images.server") // ghcr 镜像 tag 无 v 前缀(v-tag 恒 404)
	compose, err1 := os.ReadFile(v.env.Root + "/deploy/nas/compose.yml")
	envx, err2 := os.ReadFile(v.env.Root + "/deploy/nas/env.example")
	if err1 == nil && err2 == nil &&
		strings.Contains(string(compose), "PB_IMAGE_TAG:-"+pin) &&
		strings.Contains(string(envx), "PB_IMAGE_TAG="+pin) {
		v.ok("deploy/nas 模板钉版 = %s", pin)
	} else {
		v.fail("deploy/nas 模板钉版 ≠ %s", pin)
	}
	// 根 compose（hub#371）：README 快速开始入口的缺省 tag 同样归列车管
	// （此前只管 deploy/nas ⇒ 根编排一直 :-latest，且 compose 对已存在的
	// 本地 latest 不会自动 re-pull，升了版本行为没变）。
	rootC, errR := os.ReadFile(v.env.Root + "/docker-compose.yml")
	if errR == nil &&
		strings.Contains(string(rootC), "ghcr.io/pigeonbox/server:${PB_IMAGE_TAG:-"+pin+"}") &&
		strings.Contains(string(rootC), "ghcr.io/pigeonbox/frontend:${PB_IMAGE_TAG:-"+pin+"}") {
		v.ok("根 compose 钉版 = %s", pin)
	} else {
		v.fail("根 compose 钉版 ≠ %s", pin)
	}
	kust, err := os.ReadFile(v.env.Root + "/deploy/k8s/overlays/prod/kustomization.yaml")
	if err == nil && strings.Contains(string(kust), "newTag: "+pin) {
		v.ok("k8s prod overlay newTag = %s", pin)
	} else {
		v.fail("k8s prod overlay newTag ≠ %s", pin)
	}
	// hub#360：base 不能停在 latest（base 是被复制的模板），且必须与本车
	// 钉版同值（bump 同步改写，防 base 落后 overlay）。
	baseS, errB1 := os.ReadFile(v.env.Root + "/deploy/k8s/base/deployment.yaml")
	baseF, errB2 := os.ReadFile(v.env.Root + "/deploy/k8s/base/frontend-deployment.yaml")
	if errB1 == nil && errB2 == nil &&
		strings.Contains(string(baseS), "ghcr.io/pigeonbox/server:"+pin) &&
		strings.Contains(string(baseF), "ghcr.io/pigeonbox/frontend:"+pin) {
		v.ok("k8s base 镜像钉版 = %s", pin)
	} else {
		v.fail("k8s base 镜像钉版 ≠ %s", pin)
	}
	gowork, err := os.ReadFile(v.env.Root + "/go.work")
	if err == nil && regexp.MustCompile(`(?m)^replace `).Match(gowork) {
		v.fail("go.work 仍存在版本化 replace(应纯 use 映射)")
	} else {
		v.ok("go.work 纯 use 映射")
	}
}

func (v *verifier) section4NAS() {
	headf("── 4. NAS 打包三仓物化(qnap 已切原生走第 6/7 节)")
	pin := v.tf.Get("images.server")
	if !v.ci {
		// 本地:直接跑 hub 的 sync.sh check --all(单一实现)
		out, err := shellCombined(v.env.Root, "bash", "deploy/nas/sync.sh", "check", "--all")
		if err != nil {
			v.fail("NAS 四仓与 hub 模板漂移(跑 make nas-sync)")
			for _, ln := range splitLines(out) {
				fmt.Printf("      %s\n", ln)
			}
			return
		}
		v.ok("sync.sh check --all 一致")
		return
	}
	// ⚠️ CI 分支**只查镜像钉版计数**（不查逐字漂移），这是刻意保持「轻」：
	//   本分支在 bump PR 阶段就跑，那时物化还没合进 main ⇒ 读 main 必然是
	//   上一车内容（见下面 inFlight 降级）。
	//   逐字漂移另有两处覆盖：① NAS 三仓各自 CI 的「共享资产与 hub 模板对齐」
	//   （sync.sh **单仓模式** --dir）；② advance 终验的 ci=false 分支
	//   （sync.sh **check --all**，见 advance.go 的注释）。
	cpath := map[string]string{"synology": "spk/package/compose.yml", "qnap": "qpkg/shared/compose.yml"}
	for _, p := range platforms {
		cp := cpath[p]
		if cp == "" {
			cp = "deploy/compose.yml"
		}
		content, err := v.env.Raw(p + "/main/" + cp)
		if err != nil {
			v.failUnavailable("%s compose 拉取失败", p)
			continue
		}
		n := strings.Count(content, "PB_IMAGE_TAG:-"+pin)
		if n == 2 {
			v.ok("%s compose 钉版 = %s", p, pin)
		} else if v.inFlight {
			// CI 从 main 读物化产物,bump PR 未合并时必然旧值——主分支对账项降级
			// (v1 此处恒 fail,bump PR 的 train-verify 一直红着无人管;v2 advance
			// 以 checks 绿合并 PR,必须修,否则列车卡死)
			v.warnCount("列车进行中·%s compose 钉版漂移(期望 %s×2,实得 %d;等 bump PR 合并)", p, pin, n)
		} else {
			v.fail("%s compose 钉版漂移(期望 %s×2,实得 %d)", p, pin, n)
		}
	}
}

func (v *verifier) section5GoModPins() {
	headf("── 5. go.mod 钉版(main)")
	check := func(repo, ref string, pins [][2]string) {
		gm, err := v.env.Raw(repo + "/" + ref + "/go.mod")
		if err != nil || gm == "" {
			// 拉取失败=判据不可用 ⇒ 计入失败(pigeonbox#326:旧口径只告警 ⇒
			// 三个仓的钉版一条没查,verify 仍返回 0 ⇒ 静默绿)。
			v.failUnavailable("%s go.mod 拉取失败", repo)
			return
		}
		for _, p := range pins {
			v.pinchk(gm, p[0], p[1], repo+"→"+p[0], true)
		}
	}
	check("server", "main", [][2]string{
		{"core", v.tf.Get("lib.core")},
		{"contracts", v.tf.Get("lib.contracts")},
		{"kit", v.tf.Get("lib.kit")},
	})
	check("core", "main", [][2]string{
		{"contracts", v.tf.Get("lib.contracts")},
		{"kit", v.tf.Get("lib.kit")},
	})
	check("p2p", "main", [][2]string{{"kit", v.tf.Get("lib.kit")}})
}

func (v *verifier) section6Terminals() {
	headf("── 6. 终端仓钉版与双写面")
	kit := v.tf.Get("lib.kit")
	for _, t := range []string{"fnos", "openwrt", "qnap"} {
		corePin := v.tf.Get("terminal." + t + ".core_pin")
		tag := v.tf.Get("terminal." + t + ".tag")
		br := defBranch(t)
		v.tagchk(t, tag, t)
		if gm, err := v.env.Raw(t + "/" + br + "/go.mod"); err == nil && gm != "" {
			v.pinchk(gm, "core", corePin, t+"→core", true)
			v.pinchk(gm, "kit", kit, t+"→kit", true)
		} else {
			v.failUnavailable("%s go.mod 拉取失败", t)
		}
		// 悬空钉版守卫(fnos v1.2.7 教训):tag 上的 go.mod 也必须钉对
		if v.env.TagExists(t, tag) {
			if gm, err := v.env.Raw(t + "/" + tag + "/go.mod"); err == nil && gm != "" {
				v.pinchk(gm, "core", corePin, t+"@tag→core(fnos v1.2.7 悬空钉版守卫)", false)
			} else {
				v.failUnavailable("%s tag 上 go.mod 拉取失败", t)
			}
		}
	}
	// fnos manifest / openwrt tag(v1 第 6 节余项)
	fv := v.tf.Get("terminal.fnos.version")
	mani, merr := v.env.Raw("fnos/master/fnos/manifest")
	switch {
	case merr != nil:
		// 拉取失败=判据不可用,不得谎报成「≠ 漂移」(读不到 ≠ 不一致)。
		v.failUnavailable("fnos manifest 拉取失败")
	case manifestVersion(mani) == fv:
		v.ok("fnos manifest = %s", fv)
	default:
		v.softFail("fnos manifest ≠ %s", fv)
	}
	ov := v.tf.Get("terminal.openwrt.version")
	if v.env.TagExists("openwrt", "v"+ov) {
		v.ok("openwrt tag v%s", ov)
	} else if v.state == "draft" {
		v.warnCount("openwrt tag v%s 缺", ov)
	} else {
		v.fail("openwrt tag v%s 缺", ov)
	}

	dv := v.tf.Get("terminal.desktop.version")
	v.tagchk("desktop", v.tf.Get("terminal.desktop.tag"), "desktop")
	dt, derr := v.env.Raw("desktop/main/src-tauri/tauri.conf.json")
	switch {
	case derr != nil || dt == "":
		v.failUnavailable("desktop tauri.conf.json 拉取失败")
	case strings.Contains(dt, `"version": "`+dv+`"`):
		v.ok("desktop tauri.conf.json = %s", dv)
	default:
		v.softFail("desktop tauri.conf.json ≠ %s", dv)
	}
	// desktop sidecar 的 p2pc 钉版校验（2026-10-22 Wave B' 随 sidecar 退役一并移除：
	// 桌面端不再随包 p2pc 直传 sidecar，直传改由独立应用 PigeonBeam 提供；
	// 桌面端只做 Box 纯客户端。desktop 侧的 p2pc 完整性校验责任随之移交 p2p 仓的
	// 自身发布链（那里才有 checksums 清单）。
	// 锁文件版本必须与列车同号：只写 Cargo.toml 会让 Cargo.lock 永远停在
	// 上一趟(实测 desktop-v2.2.0 的锁文件仍写 2.0.5)——`cargo build --locked`
	// 直接失败。
	lock, lerr := v.env.Raw("desktop/main/src-tauri/Cargo.lock")
	switch {
	case lerr != nil || lock == "":
		v.failUnavailable("desktop Cargo.lock 拉取失败")
	case strings.Contains(lock, `name = "pigeonbox-desktop"`+"\nversion = \""+dv+"\""):
		v.ok("desktop Cargo.lock 版本 = %s", dv)
	default:
		v.softFail("desktop Cargo.lock 版本 ≠ %s(--locked 构建会失败)", dv)
	}
}

func manifestVersion(content string) string {
	for _, ln := range splitLines(content) {
		if strings.HasPrefix(ln, "version=") {
			return strings.TrimPrefix(ln, "version=")
		}
	}
	return ""
}

func (v *verifier) section7VersionFiles() {
	headf("── 7. 终端 VERSION/DEPS.env(灰度开关)")
	if v.tf.Get("features.version_files") != "true" {
		v.warnCount("features.version_files=false:各仓 VERSION/DEPS.env 尚未启用(首次列车 bump 自动开启)")
		return
	}
	for _, t := range []string{"fnos", "openwrt", "desktop", "synology", "qnap", "ugreen", "terramaster"} {
		want := v.tf.Get("terminal." + t + ".version")
		got, err := v.env.Raw(t + "/" + defBranch(t) + "/VERSION")
		if err != nil {
			v.failUnavailable("%s VERSION 拉取失败", t)
			continue
		}
		if strings.TrimSpace(got) == want {
			v.ok("%s VERSION = %s", t, want)
		} else {
			v.softFail("%s VERSION ≠ %s(发版走 train bump,勿手改)", t, want)
		}
	}
	for _, t := range []string{"fnos", "openwrt", "qnap"} {
		de, err := v.env.Raw(t + "/" + defBranch(t) + "/DEPS.env")
		if err != nil {
			// 读不到 ≠ 不一致:拉取失败计「判据不可用」,不谎报成 DEPS 漂移。
			v.failUnavailable("%s DEPS.env 拉取失败", t)
			continue
		}
		if depsValue(de, "CORE_PIN") == v.tf.Get("terminal."+t+".core_pin") {
			v.ok("%s DEPS CORE_PIN", t)
		} else {
			v.softFail("%s DEPS CORE_PIN ≠ train.yaml", t)
		}
	}
	// fnos/qnap/openwrt web 自包含,钉版=frontend-core tgz
	fcore := v.tf.Get("lib.frontend-core")
	for _, t := range []string{"fnos", "qnap", "openwrt"} {
		de, err := v.env.Raw(t + "/" + defBranch(t) + "/DEPS.env")
		if err != nil {
			// 读不到 ≠ 不一致:拉取失败计「判据不可用」,不谎报成 DEPS 漂移。
			v.failUnavailable("%s DEPS.env 拉取失败", t)
			continue
		}
		if depsValue(de, "FRONTEND_CORE_PIN") == fcore {
			v.ok("%s DEPS FRONTEND_CORE_PIN = %s", t, fcore)
		} else {
			v.softFail("%s DEPS FRONTEND_CORE_PIN ≠ %s", t, fcore)
		}
	}
	// p2pc 终端钉版(Phase 2② 2026-10-16):**NAS 三端** DEPS.env P2PC_REF =
	// terminal.p2pc_ref(随带 p2pc 独立钉版,缺省冻结不随列车,仅显式
	// --set p2pc_ref 才动;旧 yaml 无此键回退 lib.p2p 保兼容)。
	// 2026-10-22 Wave B':server 镜像不再随包 p2pc(.p2pc-version 钉版点退休)、
	// desktop 不再随包 sidecar(terminal.desktop.p2pc 键退休)——两处校验同步移除。
	p2pcPin := v.tf.Get("terminal.p2pc_ref")
	if p2pcPin == "" {
		p2pcPin = v.tf.Get("lib.p2p")
	}
	for _, t := range []string{"fnos", "openwrt", "qnap"} {
		de, err := v.env.Raw(t + "/" + defBranch(t) + "/DEPS.env")
		if err != nil {
			// 读不到 ≠ 不一致:拉取失败计「判据不可用」,不谎报成 DEPS 漂移。
			v.failUnavailable("%s DEPS.env 拉取失败", t)
			continue
		}
		if depsValue(de, "P2PC_REF") == p2pcPin {
			v.ok("%s DEPS P2PC_REF = %s", t, p2pcPin)
		} else {
			v.softFail("%s DEPS P2PC_REF ≠ %s(terminal.p2pc_ref)", t, p2pcPin)
		}
	}
}

func depsValue(content, key string) string {
	for _, ln := range splitLines(content) {
		if strings.HasPrefix(ln, key+"=") {
			return strings.TrimSpace(strings.TrimPrefix(ln, key+"="))
		}
	}
	return ""
}

// anyTrainBumpPR 判定：一批 open PR 的 head 分支里，是否存在**列车 bump PR**。
//
// 判据只看 `train/` 前缀，**不绑定具体车次**——因为在途窗口里
// train.yaml 可能还停在**上一趟车**（hub 的 bump PR 未合），
// 而组件仓的 bump PR 已是**下一趟**（train/4.6.5）⇒
// 只认 `train/<train.yaml 的车次>` 会**一个都找不到** ⇒ 漏判在途 ⇒
// 拿旧车次比新车次 ⇒ 报一堆**假漂移** ⇒ 无关 PR 被红
// （2026-10-31 实测：pigeonbox#224 被 Train Verify 判红，
//
//	期望 4.6.4 / 实得 4.6.5 —— 那时 hub 的 train/4.6.5 bump PR 还开着）。
func anyTrainBumpPR(heads []string) bool {
	for _, h := range heads {
		if strings.HasPrefix(strings.TrimSpace(h), "train/") {
			return true
		}
	}
	return false
}

// inFlightRepos 列车在途探测的仓表：任一仓存在未合并的 train/<TRAIN> bump PR
// 即视为"列车进行中"，主分支对账项降级告警。
//
// server 必须在列——它同样有 bump PR（advance.go 的 bumpPRRepos）。漏列会让
// server 的 bump 未合并时 verify 硬红（在途态被当终态），与 1.24.0/1.24.1
// 那次"列表漏项"事故同型，只是方向相反：那次是失明（该查的没查），这次是
// 假红（不该红的红了）。两表必须一致，由 test 钉住。
var inFlightRepos = []string{
	"pigeonbox", "frontend", "server", "fnos", "openwrt",
	"desktop", "synology", "qnap", "ugreen", "terramaster",
}

func (v *verifier) section8FrontendContracts() {
	headf("── 8. 前端双仓契约消费(core 拆分后: contracts→core→壳)")
	fcore := v.tf.Get("lib.frontend-core")
	contracts := v.tf.Get("lib.contracts")
	serverV := v.tf.Get("images.server")
	tgzCore := "pigeonbox-frontend-core-" + strings.TrimPrefix(fcore, "v") + ".tgz"
	tgzContracts := "pigeonbox-contracts-" + strings.TrimPrefix(contracts, "v") + ".tgz"

	// frontend-core 的 contracts 钉版：同样量**tag**（消费方拿到的就是它）
	if pj, err := v.env.Raw("frontend-core/" + fcore + "/package.json"); err == nil && pj != "" {
		if strings.Contains(pj, tgzContracts) {
			v.ok("frontend-core contracts tgz = %s（tag %s）", contracts, fcore)
		} else {
			// 读 tag=已发布内容:列车进行中(in-flight)降级告警
			v.softFail("frontend-core contracts tgz ≠ %s（tag %s）", contracts, fcore)
		}
	} else {
		v.failUnavailable("frontend-core package.json 拉取失败")
	}
	if pj, err := v.env.Raw("frontend/main/package.json"); err == nil && pj != "" {
		if strings.Contains(pj, tgzCore) {
			v.ok("frontend(壳) frontend-core tgz = %s", fcore)
		} else {
			v.softFail("frontend(壳) frontend-core tgz ≠ %s", fcore)
		}
		// 同上：仅当声明了 @pigeonbox/contracts 才查
		if strings.Contains(pj, "@pigeonbox/contracts") {
			if strings.Contains(pj, tgzContracts) {
				v.ok("frontend(壳) contracts tgz = %s", contracts)
			} else {
				v.softFail("frontend(壳) contracts tgz ≠ %s", contracts)
			}
		}
	} else {
		v.failUnavailable("frontend package.json 拉取失败")
	}
	// frontend-core 自身的版本元数据必须与 lib.frontend-core 一致——三处版本源
	// (VERSION / package.json / tag)此前互相打架(0.3.0 / 0.7.3 / v0.8.1)，
	// 而列车既不写它们也不查它们，漂移无人发现。
	//
	// ⚠️ 量**钉版的 tag**，不是 main（2026-10-23 修）：库线 main 的版本元数据会
	// **先于发版**被抬高（「chore: 版本 X → Y（发布 vY 的前置）」是既定流程，
	// tag 随后才打）⇒ 读 main 时，任何「别的库线发版在制品」都会让**与它无关
	// 的车**判红。实测：3.3.6 钉 v0.11.9（已发布、含修复），而 main 已被下一版
	// 0.11.10 抬高 ⇒ 假红，且车永远进不了 shipped（还挡住下一趟车开）。
	// 消费方拿到的是 **tag 的内容**（tgz 从 tag 构建）⇒ 对账必须量 tag。
	fcoreNoV := strings.TrimPrefix(fcore, "v")
	vf, verr := v.env.Raw("frontend-core/" + fcore + "/VERSION")
	switch {
	case verr != nil:
		v.failUnavailable("frontend-core VERSION 拉取失败")
	case strings.TrimSpace(vf) == fcoreNoV:
		v.ok("frontend-core VERSION = %s（tag %s）", fcoreNoV, fcore)
	default:
		v.softFail("frontend-core VERSION ≠ %s（tag %s）", fcoreNoV, fcore)
	}
	pj2, perr := v.env.Raw("frontend-core/" + fcore + "/package.json")
	switch {
	case perr != nil || pj2 == "":
		v.failUnavailable("frontend-core package.json 拉取失败")
	case strings.Contains(pj2, `"version": "`+fcoreNoV+`"`):
		v.ok("frontend-core package.json 版本 = %s（tag %s）", fcoreNoV, fcore)
	default:
		v.softFail("frontend-core package.json 版本 ≠ %s（tag %s）", fcoreNoV, fcore)
	}
	// 平台仓 web/:tgz 钉版 + 包体版本=前端列车号(页脚「前端版本」)
	for _, t := range []string{"fnos", "qnap", "openwrt"} {
		pj, err := v.env.Raw(t + "/" + defBranch(t) + "/web/package.json")
		if err != nil || pj == "" {
			v.failUnavailable("%s/web package.json 拉取失败", t)
			continue
		}
		if strings.Contains(pj, tgzCore) {
			v.ok("%s/web frontend-core tgz = %s", t, fcore)
		} else {
			v.softFail("%s/web frontend-core tgz ≠ %s", t, fcore)
		}
		// contracts tgz 同样要钉在列车号上(此前只查 frontend-core 那条，
		// 消费方的 contracts 钉版常年停在旧版且不可见)。
		// 仅当该 manifest 确实声明了 @pigeonbox/contracts 才查——有的平台
		// web/ 只消费 frontend-core tgz（类型随其传递），不直接依赖 contracts，
		// 对这类仓查 contracts tgz 是假阳性。
		if strings.Contains(pj, "@pigeonbox/contracts") {
			if strings.Contains(pj, tgzContracts) {
				v.ok("%s/web contracts tgz = %s", t, contracts)
			} else {
				v.softFail("%s/web contracts tgz ≠ %s", t, contracts)
			}
		}
		if strings.Contains(pj, `"version": "`+serverV+`"`) {
			v.ok("%s/web 版本 = %s(前端列车号)", t, serverV)
		} else {
			v.softFail("%s/web 版本 ≠ %s(页脚「前端版本」应随列车)", t, serverV)
		}
	}
}

// section8bContractsCopies 校验「消费仓的 node_modules 里只有一份 @pigeonbox/contracts」。
//
// 2026-10-25 实录（3.3.28 终验）：frontend-core v0.11.21 的 package.json 仍钉
// contracts v0.18.6，而壳钉 v0.18.7 ⇒ 壳仓装出来是**两份** contracts：
//
//	node_modules/@pigeonbox/contracts                              → 0.18.7（壳的钉版）
//	node_modules/@pigeonbox/frontend-core/node_modules/@pigeonbox/contracts → 0.18.6
//
// npm 不去重不同版本 ⇒ frontend-core 源码的 `import type` 从 nested 那份解析，
// 壳里存在**两份类型定义**。本次 contracts 的 TS 载荷逐字节相同，所以 typecheck
// 绿、页面正常——但下次 contracts 改 TS 载荷就会真炸（壳里两份类型不兼容）。
// 「没炸」不等于「对」，而根因（库线钉版滞后）只能靠机械守卫常态化拦截。
//
// 判据取 **lock 的 packages 安装路径**，不用文本计数：嵌套副本的键是
// `node_modules/@pigeonbox/frontend-core/node_modules/@pigeonbox/contracts`，
// 与根副本的键前缀不同，文本子串计数极易漏判（漏判=守卫形同虚设）。
func (v *verifier) section8bContractsCopies() {
	headf("── 8b. 消费仓 @pigeonbox/contracts 副本唯一性")
	for _, t := range []struct{ repo, path string }{
		{"frontend", "package-lock.json"},
		{"fnos", "web/package-lock.json"},
		{"qnap", "web/package-lock.json"},
		{"openwrt", "web/package-lock.json"},
	} {
		raw, err := v.env.Raw(t.repo + "/" + defBranch(t.repo) + "/" + t.path)
		if err != nil || raw == "" {
			// 拉取失败=判据不可用 ⇒ 判红（pigeonbox#326：「别让列车卡在网络抖动」
			// 的旧口径正是「判据不可用 ⇒ 判绿」的温床——没核对的项不许静默放行，
			// 退出码 2 让 CI 能区分「重试/修链路」与「修版本」）。
			v.failUnavailable("%s %s 拉取失败", t.repo, t.path)
			continue
		}
		n, err := countContractsCopies(raw)
		if err != nil {
			// 解析口径坏了 ⇒ **硬失败**（守卫自身失灵时不能沉默：那正是「假绿」的温床）。
			// 归类「判据不可用」：副本数无法核实 = 未核对，不是「副本数不一致」。
			v.failUnavailable("%s %s 解析失败(%v)——无法确认 contracts 副本数", t.repo, t.path, err)
			continue
		}
		if n == 1 {
			v.ok("%s %s: @pigeonbox/contracts 恰好 1 份", t.repo, t.path)
		} else {
			v.softFail("%s %s: @pigeonbox/contracts 有 %d 份(应恰好 1 份)——库线钉版与消费方不一致", t.repo, t.path, n)
		}
	}
}

// countContractsCopies 数 lock 文件里 @pigeonbox/contracts 的安装副本数。
// 只认「安装路径」键（以 node_modules/@pigeonbox/contracts 结尾），
// 不把 dependencies 段的声明当成副本（那是同一个包的引用，不是第二份实体）。
func countContractsCopies(lockJSON string) (int, error) {
	var lk struct {
		Packages map[string]json.RawMessage `json:"packages"`
	}
	if err := json.Unmarshal([]byte(lockJSON), &lk); err != nil {
		return 0, err
	}
	if lk.Packages == nil {
		return 0, errors.New("lock 无 packages 段(格式变了或内容不是 lock)")
	}
	n := 0
	for k := range lk.Packages {
		if k == "node_modules/@pigeonbox/contracts" ||
			strings.HasSuffix(k, "/node_modules/@pigeonbox/contracts") {
			n++
		}
	}
	return n, nil
}

// section8bFrontendVersionMeta 校验壳仓（frontend）的**两处版本元数据**一致，
// 且与列车号同号：package.json 的 version（npm 包版本）＋ VERSION 标记文件。
//
// 2026-10-25 实录（列车 3.3.31）：重跑 bump 时 trainctl 的「写回快照」用 main 的旧
// 内容盖掉了分支上**已抬**的版本 ⇒ package.json 停在 3.3.30 而 VERSION 已是 3.3.31
// ⇒ 两处分叉 ⇒ server 构建的「frontend 源码版本与 tag 同号」硬门拦下（那一车作废）。
//
// ⇒ 这里把「两处一致 + 与列车号同号」变成**对账项**：分叉在列车收尾前就被发现，
// 而不是等到镜像构建失败才知。
func (v *verifier) section8bFrontendVersionMeta() {
	headf("── 8b. 壳仓(frontend)版本元数据一致性")
	train := v.tf.Get("train")
	pj, err := v.env.Raw("frontend/main/package.json")
	if err != nil || strings.TrimSpace(pj) == "" {
		v.failUnavailable("frontend package.json 拉取失败")
		return
	}
	vf, err := v.env.Raw("frontend/main/VERSION")
	if err != nil || strings.TrimSpace(vf) == "" {
		v.failUnavailable("frontend VERSION 拉取失败")
		return
	}
	pkgVer := firstJSONVersion(pj)
	fileVer := strings.TrimSpace(vf)
	if pkgVer == "" {
		v.softFail("frontend package.json 里读不到 version 字段")
		return
	}
	if pkgVer == fileVer {
		v.ok("frontend 版本元数据一致(%s)", pkgVer)
	} else {
		v.softFail("frontend 版本元数据分叉(package.json=%s / VERSION=%s)", pkgVer, fileVer)
	}
	if train != "" && fileVer != "" && fileVer != train {
		v.softFail("frontend VERSION(%s)与列车号(%s)不同号", fileVer, train)
	}
}

// reJSONVersionValue 取 JSON 里第一个 "version" 字段的**值**（带捕获组）。
var reJSONVersionValue = regexp.MustCompile(`"version"\s*:\s*"([^"]*)"`)

// firstJSONVersion 取 JSON 里**第一个** "version" 字段的值（找不到返回空串）。
func firstJSONVersion(content string) string {
	m := reJSONVersionValue.FindStringSubmatch(content)
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

func (v *verifier) section9DocsMatrix() {
	headf("── 9. 文档版本矩阵(hub docs/architecture.md)")
	arch, err := os.ReadFile(v.env.Root + "/docs/architecture.md")
	if err != nil {
		v.fail("docs/architecture.md 读取失败")
		return
	}
	rows := [][2]string{
		{"contracts", v.tf.Get("lib.contracts")},
		{"core", v.tf.Get("lib.core")},
		{"frontend-core", v.tf.Get("lib.frontend-core")},
		{"server", "v" + v.tf.Get("images.server")},
		{"frontend", v.tf.Get("frontend.tag")},
		{"fnos", v.tf.Get("terminal.fnos.version")},
		{"openwrt", v.tf.Get("terminal.openwrt.version")},
		{"qnap", v.tf.Get("terminal.qnap.version")},
		{"p2p", v.tf.Get("lib.p2p")},
		{"kit", v.tf.Get("lib.kit")},
		{"desktop", v.tf.Get("terminal.desktop.tag")},
	}
	content := string(arch)
	for _, r := range rows {
		if r[1] == "" {
			// 归档库线(kit)在 train.yaml 留空:无版本可对,跳过而非误报滞后
			continue
		}
		re := regexp.MustCompile(`(?m)^\| ` + regexp.QuoteMeta(r[0]) + ` \|.*$`)
		m := re.FindString(content)
		if m != "" && strings.Contains(m, r[1]) {
			v.ok("architecture.md %s 含 %s", r[0], r[1])
		} else {
			v.softFail("architecture.md %s 版本滞后(期望含 %s)", r[0], r[1])
		}
	}
}

// section9bReadmeVersionTable README 版本表必须与 train.yaml 一致。
//
// 背景（2026-10-23 文档审计）：hub README 的版本表长期落后（实测落后两列车），
// 而且**没人拦** —— 列车只做版本对账、不看文档 ⇒ 每发一车就再漂一次。
// 本节把 README 版本表纳入门禁：表里每个仓的版本必须等于 train.yaml 的声明。
//
// 例外：版本列不是具体版本号的行（如 frontend 的「随 server 同 v*」）不查。
func (v *verifier) section9bReadmeVersionTable() {
	headf("── 9b. README 版本表与 train.yaml 一致")
	readme, err := os.ReadFile(v.env.Root + "/README.md")
	if err != nil {
		v.fail("README.md 读取失败: %v", err)
		return
	}
	expect := []struct{ name, version string }{
		{"contracts", v.tf.Get("lib.contracts")},
		{"core", v.tf.Get("lib.core")},
		{"frontend-core", v.tf.Get("lib.frontend-core")},
		{"p2p", v.tf.Get("lib.p2p")},
		{"server", "v" + v.tf.Get("images.server")},
		{"desktop", v.tf.Get("terminal.desktop.tag")},
		{"fnos", v.tf.Get("terminal.fnos.tag")},
		{"openwrt", v.tf.Get("terminal.openwrt.tag")},
		{"qnap", v.tf.Get("terminal.qnap.tag")},
		{"synology", v.tf.Get("terminal.synology.tag")},
		{"ugreen", v.tf.Get("terminal.ugreen.tag")},
		{"terramaster", v.tf.Get("terminal.terramaster.tag")},
		{"charts", "pigeonbox-" + v.tf.Get("charts.chart")},
	}
	for _, e := range expect {
		if e.version == "" {
			continue
		}
		line, ok := findReadmeRow(string(readme), e.name)
		if !ok {
			v.fail("README.md 缺 %s 的表格行", e.name)
			continue
		}
		if !strings.Contains(line, e.version) {
			v.fail("README.md %s 版本 ≠ %s（行：%s）", e.name, e.version, strings.TrimSpace(line))
		} else {
			v.ok("README.md %s = %s", e.name, e.version)
		}
	}
}

// findReadmeRow 在 README 表格里定位某个仓所在的行（按 "| [name](" 匹配）。
func findReadmeRow(readme, name string) (string, bool) {
	for _, line := range strings.Split(readme, "\n") {
		if strings.Contains(line, "| ["+name+"](") {
			return line, true
		}
	}
	return "", false
}

func (v *verifier) section10HubLatest() {
	headf("── 10. hub Latest(仅 shipped 态强校验)")
	if !isShippedPhase(v.state) {
		v.ok("state=%s,跳过 Latest 校验（hub 的 v%s Release 由 finalize 推 tag 后触发 release.yml 才创建）",
			v.state, v.tf.Get("train"))
		return
	}
	want := "v" + v.tf.Get("train")
	latest, fetched := v.hubLatestWithRetry(want)
	switch {
	case latest == want:
		v.ok("hub Latest = %s", want)
	case !fetched:
		// gh api 一次都没成功 = 判据不可用(查不到 ≠ 不一致)
		v.failUnavailable("hub Latest 查询失败(gh api 不可用)——无从核实")
	default:
		v.fail("hub Latest(%s) ≠ %s", orNone(latest), want)
	}
}

// 对齐检查的三态结论。
const (
	verdictOK   = "ok"
	verdictWarn = "warn"
	verdictFail = "fail"
)

// chartAlignVerdict 判定 charts 字段对齐在某 state 下的结论。
//
// 与「hub Latest」同一口径：跨仓产物只在 shipped 态强校验（charts 的提交被
// 显式推迟到镜像就位之后 ⇒ tagged 态必然还是上一车）；其余态告警。
//
// 抽成纯函数 ⇒ 可单测、负对照可实测（内联在 handler 里就没法证明「改回旧写法
// 会变红」）。
func chartAlignVerdict(state, got, want string) string {
	switch {
	case got == want:
		return verdictOK
	case isShippedPhase(state):
		return verdictFail
	default:
		return verdictWarn
	}
}

// isShippedPhase 判定「是否处于最终态（该强校验跨仓产物了）」。
//
// 列车状态机里，**下游产物不是与 state 同时到位的**，因此「非 shipped 态就强
// 校验」= 必然假失败（2026-10-24 实录，3.3.24 列车 tagged/shipped 两阶段各假红
// 一次）：
//
//   - **hub Latest**：v<train> Release 是 finalize 推 tag **之后**才由 release.yml
//     创建的（finalize 先提交 state=shipped ⇒ 那个 push 就触发了本工作流 ⇒
//     校验跑在 Release 建好之前，实测约 40 秒的窗口）；
//   - **charts**：Chart.yaml 的提交被**显式推迟**到 advance（镜像在位后才直提，
//     否则 chart 发版会指向还不存在的镜像 ⇒ install 即 ImagePullBackOff）
//     ⇒ tagged 态 charts **必然**还是上一车。
//
// ⇒ 跨仓产物只在 **shipped 态**强校验；其余态一律告警（draft/tagged/shipping）。
// 组件 tag 不在此列：tag 阶段是**先推全部组件 tag、再提交 state=tagged**
// ⇒ tagged 态 tag 必然已存在，严格校验是安全的。
func isShippedPhase(state string) bool {
	return state == "shipped"
}

// hubLatestWithRetry 取 hub 的 Latest release，**有界重试**。
//
// finalize 的时序（2026-10-24 实录）：先提交 state=shipped（**这个 push 触发
// 本工作流**）⇒ **之后**才推 hub tag ⇒ tag 才触发 release.yml 建 Release 并标
// Latest ⇒ 校验跑在 tag 推之前时 Latest 必然还是上一车（实测 release.yml 建
// Release 约需 40 秒）。
//
// ⇒ 给一个有界重试窗口：窗口内 Latest 到位即通过；窗口耗尽仍不符 ⇒ 真不一致
// （真的漏推 tag / Release 建失败）⇒ 照常判红（不削弱门禁）。
//
// 本地跑（make train-verify）用短窗口（快速反馈），CI 用长窗口（覆盖
// release.yml 的建 Release 时长）。可用环境变量覆盖。
func (v *verifier) hubLatestWithRetry(want string) (latest string, fetched bool) {
	attempts, interval := 6, 20*time.Second // CI 默认：6×20s = 2 分钟
	if !v.ci {
		attempts, interval = 3, 5*time.Second // 本地：3×5s = 15 秒
	}
	if s := os.Getenv("PB_LATEST_RETRY_ATTEMPTS"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n > 0 {
			attempts = n
		}
	}
	if s := os.Getenv("PB_LATEST_RETRY_INTERVAL"); s != "" {
		if d, err := time.ParseDuration(s); err == nil && d > 0 {
			interval = d
		}
	}
	for i := 0; i < attempts; i++ {
		if out, err := Gh("api", "repos/"+hubRepo+"/releases/latest", "--jq", ".tag_name"); err == nil {
			latest, fetched = out, true
			if latest == want {
				return latest, true
			}
		}
		if i < attempts-1 {
			v.warn("hub Latest 暂为 %s（期望 %s）——release.yml 可能仍在建 Release，%s 后重试",
				orNone(latest), want, interval)
			time.Sleep(interval)
		}
	}
	return latest, fetched
}

func (v *verifier) section11TagAnchoring() {
	headf("── 11. tag 锚定主线(远端硬对账:tag 提交必须在默认分支上)")
	// 2026-10-12 实锤:手工重打 tag 落到孤儿提交(本地检出陈旧+push 静默失败)。
	specs := [][3]string{
		{"frontend", v.tf.Get("frontend.tag"), "main"},
		{"fnos", v.tf.Get("terminal.fnos.tag"), "master"},
		{"openwrt", v.tf.Get("terminal.openwrt.tag"), "main"},
		{"qnap", v.tf.Get("terminal.qnap.tag"), "main"},
		{"synology", v.tf.Get("terminal.synology.tag"), "main"},
		{"ugreen", v.tf.Get("terminal.ugreen.tag"), "main"},
		{"terramaster", v.tf.Get("terminal.terramaster.tag"), "main"},
		{"desktop", v.tf.Get("terminal.desktop.tag"), "main"},
		{"p2p", v.tf.Get("lib.p2p"), "main"},
		// server 的 tag 名取镜像号(images.server),不是列车号——两者只在
		// 「--set server=」应急口子下才不等;按列车号对账会在该口子上
		// 锚一个不存在的 tag(真 tag 反而不受锚定检查)。
		{"server", "v" + v.tf.Get("images.server"), "main"},
	}
	for _, s := range specs {
		repo, tag, br := s[0], s[1], s[2]
		dir, ok := v.env.RepoDir(repo)
		if !ok {
			continue
		}
		if _, ferr := Git(dir, "fetch", "-q", "--tags", "origin"); ferr != nil {
			// fetch 失败 ⇒ tag/主线引用都可能是旧的 ⇒ 判据不可用(pigeonbox#326
			// 同族:吞掉后会拿陈旧 refs 判「锚定 ✓」)。
			v.failUnavailable("%s fetch 失败——tag 锚定无从核实", repo)
			continue
		}
		tc, err := Git(dir, "rev-parse", "-q", "--verify", "refs/tags/"+tag+"^{commit}")
		if err != nil || tc == "" {
			v.warnCount("%s tag %s 缺失(draft 期容忍;shipped 态应存在)", repo, tag)
			continue
		}
		verdict, verr := tagAnchorVerdict(dir, tc, br)
		switch verdict {
		case anchorVerdictAnchored:
			v.ok("%s tag %s 锚定 origin/%s", repo, tag, br)
		case anchorVerdictUndetermined:
			// 不可判定 ≠ 漂移（pigeonbox#467）：判红会让人按文案「删 tag 重打」，
			// 而那会把一个**正确**的 tag 删掉 ⇒ 假红升级成真事故。
			v.failUnavailable("%s tag %s 与 origin/%s 的祖先关系不可判定（检出仍为浅克隆，历史被截断）: %v", repo, tag, br, verr)
		default:
			v.fail("%s tag %s 不在 origin/%s 上(孤儿/错位 tag——删 tag 重打到主线提交)", repo, tag, br)
		}
	}
}

// ── tag 锚定主线：三态判定（pigeonbox#467）────────────────────────────────
//
// 为什么要三态：判据只有「是/否」两态时，**不可判定**会被当成「否」。
// 浅克隆检出下 git merge-base --is-ancestor 只能看到本地已有的历史；
// 浅克隆把 tag 提交与主线 tip 之间的路径 graft 掉了 ⇒ 明明在主线上的 tag
// 被判成「孤儿/错位 tag」⇒ 本地 make train-verify 假红（6.10.0 实录：
// p2p v0.10.0 报「不在 origin/main 上」，而 CI 侧同车次是「0 处不一致」；
// 加深历史后同一命令返回 0）。
//
// ⚠️ git fetch --tags **不会**补齐被 graft 截断的主线历史 ⇒ 只补 tag 不够。
//
// 三态语义：
//   - anchored     ：确认在 origin/<br> 的历史上；
//   - notAnchored  ：**完整历史**下确认不是祖先（真孤儿/错位 tag）；
//   - undetermined ：检出仍是浅克隆或加深失败 ⇒ 本次没核对清楚 ≠ 漂移。
const (
	anchorVerdictAnchored     = "anchored"
	anchorVerdictNotAnchored  = "notAnchored"
	anchorVerdictUndetermined = "undetermined"
)

// 浅克隆加深参数：轮次 × 每轮深度 = 最多回补 shallowDeepenRounds*shallowDeepenStep
// 个提交。200×5 = 1000 提交，足够覆盖「tag 在近千次提交内」这一常态；再老的
// tag 仍不可判定 ⇒ 报 unavailable（不判红）。
// ⚠️ 用 var 而非 const：测试要能把加深窗口调小，用来构造「加深成功但仍补不满
// 历史」这条路径（不可判定的一个来源）。
var (
	shallowDeepenRounds = 5
	shallowDeepenStep   = 200
)

// gitIsShallow 判定检出是否为浅克隆。
//
// ⚠️ 不能用 GitOK：git rev-parse --is-shallow-repository 永远 exit 0（输出
// true/false），GitOK 会永远返回 true ⇒ 判据会永远走「浅克隆」分支。
func gitIsShallow(dir string) bool {
	out, err := Git(dir, "rev-parse", "--is-shallow-repository")
	if err != nil {
		return false
	}
	return strings.TrimSpace(out) == "true"
}

// tagAnchorVerdict 判定 tag 的提交是否落在 origin/<br> 的历史上（见上）。
//
// 返回值第二项是「不可判定的原因」，供文案用。
func tagAnchorVerdict(dir, tagCommit, br string) (string, error) {
	if gitIsShallow(dir) {
		// 有界加深：先补历史，再判祖先关系。
		for i := 0; i < shallowDeepenRounds; i++ {
			if _, err := Git(dir, "fetch", "-q", "--deepen="+strconv.Itoa(shallowDeepenStep), "origin"); err != nil {
				return anchorVerdictUndetermined, fmt.Errorf("浅克隆加深历史失败: %w", err)
			}
			if !gitIsShallow(dir) {
				break
			}
		}
	}
	if GitOK(dir, "merge-base", "--is-ancestor", tagCommit, "origin/"+br) {
		return anchorVerdictAnchored, nil
	}
	if gitIsShallow(dir) {
		// 加深后仍是浅克隆 ⇒ 历史仍被截断 ⇒ 不可判定。
		return anchorVerdictUndetermined, fmt.Errorf("检出仍为浅克隆，历史不足")
	}
	return anchorVerdictNotAnchored, nil
}

// section12ReleaseManifest 校验机器可读 release manifest(pigeonbox#363 v1 /
// #382 v2)。清单是派生品:数据源=train.yaml+远端 tag+制品事实(bump/状态推进
// 自动再生成)。校验四层:①结构(schema/车次/契约/镜像)与 train.yaml 一致;
// ②各仓条目与 train.yaml 逐条一致(含缺失/多余/重复条目);③已记 commit 的
// 条目远端 SHA 必须逐字相等(源码↔清单);④artifacts[] 的镜像 digest / 平台包
// sha256 与 registry/Release 逐项一致(制品↔清单,见 artifacts.go)。
// commit 留空(生成时 tag 未发布)只告警——tag 存在性由 section1 权威把守。
func (v *verifier) section12ReleaseManifest() {
	headf("── 12. release manifest(%s,机器可读)", manifestRel)
	b, err := os.ReadFile(v.env.Root + "/" + manifestRel)
	if err != nil {
		v.fail("release/manifest.json 读取失败: %v(重跑 trainctl manifest 生成)", err)
		return
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		v.fail("release/manifest.json 解析失败: %v", err)
		return
	}
	switch m.Schema {
	case manifestSchema:
	case manifestSchemaV1:
		// 老列车兼容口径(pigeonbox#382):v1 没有 artifacts,pigeonbox#363
		// 已发列车不因格式升级而假红;artifacts 缺失在下面按 v1 告警。
	default:
		v.fail("manifest schema=%q 不识别(支持 %s/%s)——重跑 trainctl manifest",
			m.Schema, manifestSchemaV1, manifestSchema)
	}
	if m.Train != v.tf.Get("train") {
		v.fail("manifest train=%s ≠ train.yaml %s——清单滞后,重跑 trainctl manifest",
			orNone(m.Train), v.tf.Get("train"))
	}
	if m.Contract != v.tf.Get("lib.contracts") {
		v.fail("manifest contract=%s ≠ lib.contracts %s", orNone(m.Contract), orNone(v.tf.Get("lib.contracts")))
	}
	for _, k := range []string{"server", "frontend"} {
		want := v.tf.Get("images." + k)
		if got := m.Images[k]; got != want {
			v.fail("manifest images.%s=%s ≠ %s", k, orNone(got), orNone(want))
		} else {
			v.ok("manifest images.%s = %s", k, want)
		}
	}
	byRepo := make(map[string]ManifestEntry, len(m.Repos))
	for _, e := range m.Repos {
		if _, dup := byRepo[e.Repo]; dup {
			v.fail("manifest 含重复条目 %s", e.Repo)
			continue
		}
		byRepo[e.Repo] = e
	}
	for _, sp := range manifestSpecs(v.tf) {
		e, ok := byRepo[sp.repo]
		if !ok {
			v.fail("manifest 缺 %s 条目——重跑 trainctl manifest", sp.repo)
			continue
		}
		delete(byRepo, sp.repo)
		if e.Kind != sp.kind || e.Version != sp.version || e.Tag != sp.tag {
			v.fail("manifest %s=(kind=%s ver=%s tag=%s) ≠ 期望(kind=%s ver=%s tag=%s)——重跑 trainctl manifest",
				sp.repo, e.Kind, orNone(e.Version), orNone(e.Tag),
				sp.kind, orNone(sp.version), orNone(sp.tag))
			continue
		}
		v.manifestCommitChk(sp.repo, e)
	}
	for repo := range byRepo {
		v.fail("manifest 含 train.yaml 之外的条目 %s——重跑 trainctl manifest", repo)
	}
	v.manifestArtifactsChk(&m)
}

// manifestCommitChk 核对单条目的 commit 面(制品↔清单)。
func (v *verifier) manifestCommitChk(repo string, e ManifestEntry) {
	if e.Commit == "" {
		v.warnCount("manifest %s@%s 未记 commit(生成时 tag 未发布;重跑 trainctl manifest 补齐)",
			repo, e.Tag)
		return
	}
	got, err := v.env.TagSHA(repo, e.Tag)
	if err != nil {
		v.failUnavailable("manifest %s tag %s 远端 SHA 读取失败——commit 无从核对: %v", repo, e.Tag, err)
		return
	}
	if got == "" {
		v.fail("manifest %s 记有 commit 但远端无 tag %s——清单与制品脱节", repo, e.Tag)
		return
	}
	if got != e.Commit {
		v.fail("manifest %s@%s commit=%s ≠ 远端 %s", repo, e.Tag, shaShort(e.Commit), shaShort(got))
		return
	}
	v.ok("manifest %s@%s commit=%s", repo, e.Tag, shaShort(got))
}
