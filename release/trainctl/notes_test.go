package main

import (
	"strings"
	"testing"
)

// splitMarkdownRow 按**未转义**的 `|` 切列（`\|` 属于单元格内容，不是分隔符）。
//
// markdown 表格按未转义竖线分列，**反引号里的竖线也不例外**——这是本文件
// 存在的全部理由（见 TestNotesTablesHaveConsistentColumns）。
func splitMarkdownRow(line string) []string {
	s := strings.TrimSpace(line)
	cells := []string{}
	var cur strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' && i+1 < len(s) && s[i+1] == '|' {
			cur.WriteString(`\|`)
			i++
			continue
		}
		if c == '|' {
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(c)
	}
	cells = append(cells, strings.TrimSpace(cur.String()))
	if len(cells) > 0 && cells[0] == "" {
		cells = cells[1:]
	}
	if len(cells) > 0 && cells[len(cells)-1] == "" {
		cells = cells[:len(cells)-1]
	}
	return cells
}

// notesTrainFile 造一份 4.x 列车快照（两个破坏性变更清单都会渲染出来）。
func notesTrainFile(train string) *TrainFile {
	m := map[string]string{
		"train":                train,
		"images.server":        strings.TrimPrefix(train, "v"),
		"terminal.desktop.tag": "desktop-" + train,
		"terminal.fnos.tag":    train,
		"terminal.openwrt.tag": train,
		"terminal.qnap.tag":    train,
		"terminal.p2pc_ref":    "v0.9.2",
		"lib.p2p":              "v0.9.3",
		"lib.core":             "v0.32.21",
		"lib.contracts":        "v0.20.3",
		"lib.frontend-core":    "v0.11.35",
		"charts.chart":         "2.0.89",
	}
	for _, p := range platforms {
		m["terminal."+p+".tag"] = train
	}
	return &TrainFile{m: m}
}

// TestNotesTablesHaveConsistentColumns Release 说明里每张表的行必须与表头同列数。
//
// 为什么：markdown 表格按**未转义**的 `|` 分列，代码段里的竖线也不例外。
// 实弹：4.0.0 兼容层退役那张表有一行写成 `code===0 || code===200`（未转义）
// ⇒ GitHub 与 VitePress 都把它拆成 3 列，「表现」「处理」两列内容**整列消失**，
// "集成方请继续只认 0" 这条关键指引在 Release 页与文档站上都读不到。
//
// 判据打在**真正被渲染的那份文本**上（cmdNotes 的输出），而不是"我们以为的规则"：
// 守卫要能在缺陷态真的变红。
func TestNotesTablesHaveConsistentColumns(t *testing.T) {
	for _, train := range []string{"v4.0.6", "v3.3.36", "v7.0.0"} {
		notes := cmdNotes(notesTrainFile(train), train)
		lines := strings.Split(notes, "\n")
		for i := 0; i < len(lines); i++ {
			if !strings.HasPrefix(strings.TrimSpace(lines[i]), "|") {
				continue
			}
			headCols := len(splitMarkdownRow(lines[i]))
			j := i + 1
			for ; j < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[j]), "|"); j++ {
				if got := len(splitMarkdownRow(lines[j])); got != headCols {
					t.Errorf("[%s] 表格行列数不一致：表头 %d 列，该行 %d 列\n  %s",
						train, headCols, got, strings.TrimSpace(lines[j]))
				}
			}
			i = j - 1
		}
	}
}

// TestNotesEscapesPipeInCodeSpan 单元格里的代码段竖线必须写成 `\|`。
func TestNotesEscapesPipeInCodeSpan(t *testing.T) {
	notes := cmdNotes(notesTrainFile("v4.0.6"), "v4.0.6")
	if !strings.Contains(notes, `code===0 \|\| code===200`) {
		t.Error("成功码双写那行的代码段竖线未转义（应为 `\\|\\|`）——GitHub 上该行会被拆列，「表现」「处理」两列内容丢失")
	}
}

// TestNotesCarriesDockerHubGap 第5项（pigeonbox#347）：发货 notes 必须带 Docker Hub 外部缺口提示。
//
// 背景：server/frontend 两仓仓库级 secrets 实测为 0（gh secret list RC=0 且空）
// ⇒ 镜像仅推 ghcr ⇒ terramaster#99 / ugreen#132 的镜像前置未解。这条提示让
// 每次发货的 Release 页都自曝该缺口，不靠人记得。
func TestNotesCarriesDockerHubGap(t *testing.T) {
	notes := cmdNotes(notesTrainFile("v4.0.6"), "v4.0.6")
	for _, want := range []string{
		"已知外部缺口",
		"Docker Hub 未配置",
		"DOCKERHUB_USERNAME/DOCKERHUB_TOKEN",
		"terramaster#99 / ugreen#132",
	} {
		if !strings.Contains(notes, want) {
			t.Errorf("发货 notes 缺 Docker Hub 外部缺口提示（缺 %q）——Release 页不再自曝该缺口", want)
		}
	}
}

// TestSplitMarkdownRowDetectsUnescapedPipe 负对照：切列器必须能识破未转义竖线。
//
// 没有这条，TestNotesTablesHaveConsistentColumns 可能是**恒绿**（判据写错了地方），
// 缺陷态照样通过——这正是"补闸必须配负对照"要防的事。
func TestSplitMarkdownRowDetectsUnescapedPipe(t *testing.T) {
	good := "| a（`x \\|\\| y`） | b | c |"
	if got := len(splitMarkdownRow(good)); got != 3 {
		t.Errorf("已转义竖线应切出 3 列，实得 %d 列", got)
	}
	bad := "| a（`x || y`） | b | c |"
	if got := len(splitMarkdownRow(bad)); got == 3 {
		t.Error("未转义竖线应被识破（切出 >3 列），实得 3 列——切列器失效，守卫恒绿")
	}
}

// TestNotesCarries700BreakingSection 7.0.0 是破坏性发布（wire v4→v5、删净版本
// 兼容逻辑）⇒ 发货 notes 必须内联该清单，且**不能再把「联邦 wire 的 N-1 双格式」
// 列进「不受影响」**——同一页里刚宣布废止、下面又说没受影响是自相矛盾。
//
// 判据打在 cmdNotes 真正渲染的文本上（不是"我们以为的规则"）。
func TestNotesCarries700BreakingSection(t *testing.T) {
	notes := cmdNotes(notesTrainFile("v7.0.0"), "v7.0.0")
	for _, want := range []string{
		"破坏性变更（7.0.0 起）",
		"删除全部版本兼容逻辑",
		"wire v4 → v5",
		"严格等值",
		"TestNoVersionCompatSneaksBack",
		"随包 p2pc 仍为",
		"什么时候才真的断",
	} {
		if !strings.Contains(notes, want) {
			t.Errorf("7.0.0 发货 notes 缺 %q", want)
		}
	}
	if strings.Contains(notes, "联邦 wire 的 N-1 双格式、p2p 配对码") {
		t.Error("7.0.0 notes 仍把已废止的「联邦 wire 的 N-1 双格式」列进不受影响——与上节自相矛盾")
	}
	// 6.x 及以前仍应保留旧口径（历史列车的 notes 不该被 7.0.0 的废止改写）
	old := cmdNotes(notesTrainFile("v6.11.0"), "v6.11.0")
	if !strings.Contains(old, "联邦 wire 的 N-1 双格式") {
		t.Error("6.x notes 不应被 7.0.0 的废止改写——旧口径必须保留")
	}
	if strings.Contains(old, "破坏性变更（7.0.0 起）") {
		t.Error("6.x notes 不应渲染 7.0.0 的破坏清单")
	}
}

// TestNotesWireV5WhenBundled 随包 p2pc 抬到 v0.12.0+（wire v5）后，发货 notes
// 必须切到「本车起 NAS 包也讲 v5」口径；仍钉 v4 时保留「没把 v5 推进」的诚实
// 说明。两套文案由 terminal.p2pc_ref 驱动，禁止写死（2026-12-18 切换预备）。
func TestNotesWireV5WhenBundled(t *testing.T) {
	tf := notesTrainFile("v7.8.0")
	tf.m["terminal.p2pc_ref"] = "v0.13.0"
	notes := cmdNotes(tf, "v7.8.0")
	for _, want := range []string{
		"NAS 三端随带 v0.13.0（wire v5）",
		"随包 p2pc 已抬到 v0.13.0（wire v5）",
		"本车起 NAS 三端随带的 PigeonBeam 也讲 v5",
		"直传双端须同升到 ≥ v0.12.0",
	} {
		if !strings.Contains(notes, want) {
			t.Errorf("v5 随包 notes 缺 %q", want)
		}
	}
	for _, banned := range []string{
		"本次没有把 v5 推进 NAS 包",
		"随包 p2pc 仍为",
	} {
		if strings.Contains(notes, banned) {
			t.Errorf("v5 随包 notes 不应再出现 %q（口径写反）", banned)
		}
	}

	// 负对照：仍钉 v4 时必须保持旧口径（防分支写反/判据恒绿）。
	old := cmdNotes(notesTrainFile("v7.7.0"), "v7.7.0")
	if !strings.Contains(old, "随包 p2pc 仍为 v0.9.2（wire v4）") {
		t.Error("v4 钉版 notes 必须保留「随包 p2pc 仍为 ...（wire v4）」")
	}
	if !strings.Contains(old, "NAS 三端随带 v0.9.2（wire v4）") {
		t.Error("v4 钉版 notes 表格必须标注 wire v4")
	}

	if got := p2pcWireVersion("v0.12.0"); got != "v5" {
		t.Errorf("v0.12.0 应为 wire v5，got %s", got)
	}
	if got := p2pcWireVersion("v0.11.0"); got != "v4" {
		t.Errorf("v0.11.0 应为 wire v4，got %s", got)
	}
	if got := p2pcWireVersion(""); got != "v4" {
		t.Errorf("空 ref 保守按 v4，got %s", got)
	}
}
