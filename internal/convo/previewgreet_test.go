package convo

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/tzhnahida/convo/internal/clock"
)

// 2026-12-28 用户批准：早安不再是每日闹钟。先看有没有开口的来由，
// 有候选资格也不规定它必须问早、更不再拿固定句池兜底。
func TestMorningGreetingCandidate_HasAReasonOrStaysQuiet(t *testing.T) {
	now := time.Date(2026, 12, 28, 7, 30, 0, 0, time.Local)
	longAgo := now.Add(-13 * time.Hour)
	cases := []struct {
		name string
		f    MorningFacts
		want bool
	}{
		{"user came first yesterday", MorningFacts{LastMessageAt: longAgo, YesterdayFirstDir: "user", DayBeforeHadChat: true}, true},
		{"we opened yesterday -> not another scheduled hello", MorningFacts{LastMessageAt: longAgo, YesterdayFirstDir: "ai", DayBeforeHadChat: true}, false},
		{"two quiet days -> one gentle check-in", MorningFacts{LastMessageAt: longAgo, YesterdayFirstDir: "", DayBeforeHadChat: false}, true},
		{"only yesterday quiet -> no need to fuss", MorningFacts{LastMessageAt: longAgo, YesterdayFirstDir: "", DayBeforeHadChat: true}, false},
		{"talked 3h ago -> too soon", MorningFacts{LastMessageAt: now.Add(-3 * time.Hour), YesterdayFirstDir: "user"}, false},
		{"never talked -> no pretext", MorningFacts{YesterdayFirstDir: "user"}, false},
		{"already opened today -> at most once", MorningFacts{LastMessageAt: longAgo, YesterdayFirstDir: "user", OpenedToday: true}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, why := MorningGreetingCandidate(now, tc.f)
			if got != tc.want {
				t.Fatalf("candidate=%v want %v (%s)", got, tc.want, why)
			}
			if strings.TrimSpace(why) == "" {
				t.Fatal("候选结论必须带一句可排查的理由")
			}
		})
	}
}

func insertMorningTestMessage(t *testing.T, s *Store, ts, dir, origin, scene, text string) {
	t.Helper()
	id, err := s.InsertMessageFull(dir, "qq", "text", text, MsgMeta{Origin: origin, SceneKey: scene})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE convo_messages SET ts=? WHERE id=?`, ts, id); err != nil {
		t.Fatal(err)
	}
}

func TestLoadMorningFacts_ReadsRealConversationOnly(t *testing.T) {
	s := newTestStore(t)
	now := time.Date(2026, 12, 28, 11, 30, 0, 0, time.Local)
	// 前天聊过；昨天第一条是 ta 主动说的；夜里的折叠记忆与别的场景都不参与。
	insertMorningTestMessage(t, s, "2026-12-26 21:00:00", "user", "", DefaultSceneKey, "前天")
	insertMorningTestMessage(t, s, "2026-12-27 08:10:00", "user", "", DefaultSceneKey, "早安")
	insertMorningTestMessage(t, s, "2026-12-27 00:05:00", "ai", OriginAIToAI, DefaultSceneKey, "折叠记忆")
	insertMorningTestMessage(t, s, "2026-12-27 22:30:00", "ai", "", DefaultSceneKey, "晚安")
	insertMorningTestMessage(t, s, "2026-12-27 07:00:00", "user", "", "group:1034712035", "群里说的")
	f, err := s.LoadMorningFacts(now, DefaultSceneKey)
	if err != nil {
		t.Fatal(err)
	}
	if f.LastMessageAt.Format("2006-01-02 15:04:05") != "2026-12-27 22:30:00" {
		t.Fatalf("last=%v", f.LastMessageAt)
	}
	if f.YesterdayFirstDir != "user" || !f.DayBeforeHadChat {
		t.Fatalf("first=%q dayBefore=%v", f.YesterdayFirstDir, f.DayBeforeHadChat)
	}
	if ok, why := MorningGreetingCandidate(now, f); !ok {
		t.Fatalf("ta 昨天先来找过你，应有候选资格: %s", why)
	}
}

func TestMorningCandidate_SkipsWhenAlreadyOpenedToday(t *testing.T) {
	s := newTestStore(t)
	now := time.Date(2026, 12, 28, 11, 30, 0, 0, time.Local)
	insertMorningTestMessage(t, s, "2026-12-27 08:10:00", "user", "", DefaultSceneKey, "昨天")
	e := &Engine{Store: s}
	if ok, why := e.morningCandidate(now); !ok {
		t.Fatalf("应进入候选: %s", why)
	}
	if _, err := s.CounterInc("ai_opens", "2026-12-28"); err != nil {
		t.Fatal(err)
	}
	if ok, why := e.morningCandidate(now); ok {
		t.Fatal("今天已经主动开过口，不该再问早")
	} else if !strings.Contains(why, "已经主动开过口") {
		t.Fatalf("skip reason=%q", why)
	}
}

// OnTick 的接入点也要钉住：没来由时连模型都不叫、不涨 previews 计数。
func TestOnTick_PreviewWithoutReasonSkipsModel(t *testing.T) {
	c := &sitCaptureChatter{}
	e, _ := groupSpeakEngine(t, c)
	now := time.Date(2026, 12, 28, 9, 0, 0, 0, time.Local)
	old := clock.Now
	clock.Now = func() time.Time { return now }
	t.Cleanup(func() { clock.Now = old })
	insertMorningTestMessage(t, e.Store, "2026-12-28 07:00:00", "user", "", DefaultSceneKey, "刚聊过")

	if err := e.OnTick(context.Background(), TickAction{Kind: ActPreview, SlotState: StateBusy, SlotStart: "09:30"}); err != nil {
		t.Fatal(err)
	}
	if c.n != 0 || c.lastSystem != "" {
		t.Fatalf("没有由头不应调用模型，实际调用 %d 次", c.n)
	}
	if n, err := e.Store.CounterGet("previews", clock.Today()); err != nil || n != 0 {
		t.Fatalf("跳过的候选不应消耗 previews 计数: n=%d err=%v", n, err)
	}
}

func TestPreviewPrompt_CheckInIsNaturalNotAForcedGreeting(t *testing.T) {
	d := &DialogEngine{}
	p := &PersonaProfile{Name: "海梦"}
	sys := d.buildSystem(DialogInput{ActionKind: ActPreview, State: StateFree, PreviewNext: StateBusy, PreviewAt: "07:30"}, p, "ja")
	for _, want := range []string{"如果这会儿想跟 ta 说句话", "不要求用问候开头", "不追着追问"} {
		if !strings.Contains(sys, want) {
			t.Fatalf("提示词缺少 %q", want)
		}
	}
	for _, banned := range []string{"开头必须是一句问候", "不许用评论开头", "这句**今天**可以这么开口", "早 起了没"} {
		if strings.Contains(sys, banned) {
			t.Fatalf("旧的强制问候痕迹还在 %q", banned)
		}
	}
}
