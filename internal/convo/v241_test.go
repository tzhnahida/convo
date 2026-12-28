package convo

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/tzhnahida/convo/internal/clock"
)

// ——— v2.4.1 拟人升级包 ———

func TestReplyGapSeconds_rangeAndLongRatio(t *testing.T) {
	r := rand.New(rand.NewSource(42))
	old := Dice
	Dice = r.Intn // 抽样走骰子接缝, 测试自己钉种子
	defer func() { Dice = old }()
	const N = 2000
	long := 0
	for i := 0; i < N; i++ {
		g := replyGapSeconds(1.0)
		if g < 1 || g > 10 {
			t.Fatalf("gap out of range: %d", g)
		}
		if g >= 6 {
			long++
		}
	}
	ratio := float64(long) / N
	if ratio < 0.05 || ratio > 0.2 {
		t.Fatalf("long-gap ratio = %.3f, want ~0.10", ratio)
	}
}

func TestBuildSystem_v241_injections(t *testing.T) {
	d := &DialogEngine{}
	p := &PersonaProfile{Name: "小夜", Description: "测试"}
	sys := d.buildSystem(DialogInput{
		UserText: "hi",
		Slangs:   []Slang{{Phrase: "麻了", Meaning: "累到无语"}},
		// ⚠️ 显式要精确那一档: 本测试断言的是"段 9 存在且在末尾"这个**位置**事实。
		// 默认那一档(模糊时段、没有分钟)由 TestVagueNowLine_GivesFeelingNotReading 覆盖 ——
		// 两边各测各的, 不许因为改默认值就把这条一起改松。
		TimePrecise: true,
	}, p, "ja")
	for _, want := range []string{"【平时怎么聊】", "你是聊天里的朋友", "先看看 ta 这会儿最在意什么",
		"【当前时间】", "UTC", "【示例对话】", "【语言规则】", "【输出】",
		// 2026-12-28：稳定段改成正向的「日常怎么聊」，保留事实边界、群一条气泡、不用每轮提问。
		"reply 至少一条 text", "最多两个 text 项", "群聊里系统会把连续的话合成一条发",
		"说话要有依据", "不编自己的经历", "只聊自己确实经历过的事",
		"有自己的脾气", "被冒犯可以不接茬", "对方叫停、表示不想聊就停下",
		"有真好奇的再问", "也可以完全不问", "每轮最多一个", "不必每句都带口头禅",
		// 语言/表情/图片的硬边界仍要留给模型可见。
		"不猜图里没写的内容", "[QQ表情265]", "一次最多一个",
	} {
		if !strings.Contains(sys, want) {
			t.Fatalf("buildSystem missing %q", want)
		}
	}
	// 时间戳必须在最末 (缓存尾巴, 不破坏前缀); 时间行本身 ~45 字符
	if i := strings.LastIndex(sys, "【当前时间】"); i < len(sys)-70 {
		t.Fatalf("【当前时间】应在末尾: ...%s", sys[i:])
	}
}

func TestBuildSystem_v241_negativeExamples(t *testing.T) {
	d := &DialogEngine{}
	p := &PersonaProfile{Name: "小夜", Description: "测试"}
	sys := d.buildSystem(DialogInput{UserText: "hi"}, p, "ja")
	// 无梗库 → 不得出现【你会的梗】段
	if strings.Contains(sys, "【你会的梗】") {
		t.Fatalf("no-slang case should not inject 黑话表")
	}
}

// 2026-12-28 用户批准：删掉实测病灶、反面教材、教怼人和教「已读乱回只发？」的示范；
// 稳定提示只描述海梦们平时怎么说话，沟通边界交给校验层。
func TestBuildSystem_NoRoboticNegativeTeaching(t *testing.T) {
	d := &DialogEngine{}
	p := &PersonaProfile{Name: "海梦", Description: "爱笑的高二女生", Personality: "直球、元气",
		SystemPrompt: "我是喜多川海梦。喜欢cos和做衣服，说话直来直去，藏不住情绪。", Catchphrase: "わかる〜！"}
	sys := d.buildSystem(DialogInput{UserText: "今天好累"}, p, "ja")
	for _, want := range []string{"【你自己的说话方式】", "我是喜多川海梦", "平时的小习惯", "不用每句都挂"} {
		if !strings.Contains(sys, want) {
			t.Fatalf("missing positive persona wiring %q", want)
		}
	}
	for _, banned := range []string{"出现即失败", "实测病灶", "不许自证", "不许给对话画句号", "绝对不许论证", "已读乱回", "只发？", "你再说一遍试试", "我推荐费很贵的", "今天群里在聊", "实测群里", "58%"} {
		if strings.Contains(sys, banned) {
			t.Errorf("提示词还在教机器味/防御味 %q", banned)
		}
	}
}

func TestSideEffects_rememberCapAndStore(t *testing.T) {
	s := newTestStore(t)
	d := &DialogEngine{Store: s}
	for i := 0; i < 4; i++ {
		d.SideEffects(OutputFrame{
			Remember: &FrameRemember{K: "plan", V: fmt.Sprintf("第%d件事", i), Label: "事"},
		}, DialogInput{}, nil)
	}
	n, _ := s.CounterGet("ai_remember", clock.Today())
	if n != 3 {
		t.Fatalf("ai_remember counter = %d, want 3 (cap)", n)
	}
	var cnt int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM convo_memory`).Scan(&cnt)
	if cnt != 3 {
		t.Fatalf("convo_memory rows = %d, want 3", cnt)
	}
	m, err := s.SlangByPhrase("__never__") // 无关查询仅确认 store 可用
	_ = m
	_ = err
	// 记忆应为 active 且带 ai_ 前缀 mem_id
	var state, memID string
	_ = s.DB.QueryRow(`SELECT state, mem_id FROM convo_memory LIMIT 1`).Scan(&state, &memID)
	if state != "active" || !strings.HasPrefix(memID, "ai_") {
		t.Fatalf("remember 落库异常: state=%s mem_id=%s", state, memID)
	}
}

func TestSideEffects_rememberEmptyIgnored(t *testing.T) {
	s := newTestStore(t)
	d := &DialogEngine{Store: s}
	d.SideEffects(OutputFrame{Remember: &FrameRemember{K: "x", V: "   "}}, DialogInput{}, nil)
	n, _ := s.CounterGet("ai_remember", clock.Today())
	if n != 0 {
		t.Fatalf("empty remember should not count, got %d", n)
	}
}

func TestValidateFrame_rememberEmptyNoViolation(t *testing.T) {
	d := &DialogEngine{}
	v := d.ValidateFrame(OutputFrame{
		Reply:    []FrameItem{{Kind: "text", Text: "好"}},
		Remember: &FrameRemember{K: "k", V: ""},
	}, DialogInput{}, nil)
	if len(v) != 0 {
		t.Fatalf("empty remember must not trigger retry: %v", v)
	}
}
