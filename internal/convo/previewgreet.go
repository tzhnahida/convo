package convo

import (
	"database/sql"
	"strings"
	"time"

	"github.com/tzhnahida/convo/internal/log"
)

// ─────────────────────────────────────────────────────────────
// 晨间问候候选（2026-12-28 用户批准）
//
// 旧行为：每天到点必发，还要用一张固定问候池逼它「开头必须是问候」。
// 实测一个月 19/28 天以「早…」开场、只有 6 句轮换 —— 那是闹钟。
//
// 现在先过候选闸：有来由才开口，不要求必须问早，也不替它编一句兜底。
// 闸门只决定「今天早上要不要想这件事」，说什么由模型按此刻的心情和上下文写。

// MorningMinGap：距上一次真正的对话至少隔这么久，才有理由早上再开口。
const MorningMinGap = 12 * time.Hour

// MorningFacts 是候选闸要看的全部事实（时钟、消息、计数都不在这里读，方便测）。
type MorningFacts struct {
	LastMessageAt     time.Time // 私聊最近一条真实对话（任意方向；0 = 没聊过）
	YesterdayFirstDir string    // 昨天的第一条私聊是谁说的："user" / "ai" / ""=昨天没聊
	DayBeforeHadChat  bool      // 前天有没有聊过
	OpenedToday       bool      // 今天是否已经主动开过口（主动开场/预告/惦记）
}

// MorningGreetingCandidate 决定今天早上的问候是否值得进入候选。
// 返回的 reason 写进日志，方便回看为什么某天没开口。
func MorningGreetingCandidate(now time.Time, f MorningFacts) (bool, string) {
	if f.OpenedToday {
		return false, "今天已经主动开过口"
	}
	if f.LastMessageAt.IsZero() {
		return false, "还没有聊过，没有开口的由头"
	}
	if now.Sub(f.LastMessageAt) < MorningMinGap {
		return false, "距上次说话不到 12 小时"
	}
	if strings.TrimSpace(f.YesterdayFirstDir) == "user" {
		return true, "ta 昨天先来找过你"
	}
	if strings.TrimSpace(f.YesterdayFirstDir) == "" && !f.DayBeforeHadChat {
		return true, "连续两天没聊，可以轻轻问一句"
	}
	if strings.TrimSpace(f.YesterdayFirstDir) == "ai" {
		return false, "昨天是你先开的口，今天别又成了固定问候"
	}
	return false, "昨天没聊，还没到挂念的程度"
}

// LoadMorningFacts 读私聊场景里判断晨间候选要用的几条事实。
func (s *Store) LoadMorningFacts(now time.Time, sceneKey string) (MorningFacts, error) {
	var f MorningFacts
	if strings.TrimSpace(sceneKey) == "" {
		sceneKey = DefaultSceneKey
	}
	const base = ` FROM convo_messages WHERE COALESCE(origin,'') <> ? AND COALESCE(scene_key,'') = ?`

	var last sql.NullString
	err := s.DB.QueryRow(`SELECT ts`+base+` ORDER BY ts DESC, id DESC LIMIT 1`, OriginAIToAI, sceneKey).Scan(&last)
	if err != nil && err != sql.ErrNoRows {
		return f, err
	}
	if last.Valid && strings.TrimSpace(last.String) != "" {
		t, perr := time.ParseInLocation(historyTSLayout, last.String, now.Location())
		if perr != nil {
			return f, perr
		}
		f.LastMessageAt = t
	}

	startToday := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	startYesterday := startToday.AddDate(0, 0, -1)
	startDayBefore := startToday.AddDate(0, 0, -2)
	const layout = "2006-01-02 15:04:05"

	var dir string
	err = s.DB.QueryRow(`SELECT dir`+base+` AND ts >= ? AND ts < ? ORDER BY ts ASC, id ASC LIMIT 1`,
		OriginAIToAI, sceneKey, startYesterday.Format(layout), startToday.Format(layout)).Scan(&dir)
	if err != nil && err != sql.ErrNoRows {
		return f, err
	}
	if err == nil {
		f.YesterdayFirstDir = dir
	}

	var one int
	err = s.DB.QueryRow(`SELECT 1`+base+` AND ts >= ? AND ts < ? LIMIT 1`,
		OriginAIToAI, sceneKey, startDayBefore.Format(layout), startYesterday.Format(layout)).Scan(&one)
	if err != nil && err != sql.ErrNoRows {
		return f, err
	}
	f.DayBeforeHadChat = err == nil
	return f, nil
}

// morningCandidate 把候选闸接到真实存储和计数器上。读不到事实时宁可不开口：
// 预报机器坏了，不该变成给用户发「早 起了没」。
func (e *Engine) morningCandidate(now time.Time) (bool, string) {
	f, err := e.Store.LoadMorningFacts(now, DefaultSceneKey)
	if err != nil {
		log.Warn("convo:engine", "晨间候选读取失败，今天先不主动问候: %v", err)
		return false, "候选事实读取失败"
	}
	today := now.Format("2006-01-02")
	for _, name := range []string{"ai_opens", "previews", "noinput"} {
		n, cerr := e.Store.CounterGet(name, today)
		if cerr != nil {
			log.Warn("convo:engine", "晨间候选计数读取失败 (%s): %v", name, cerr)
			return false, "候选计数读取失败"
		}
		if n > 0 {
			f.OpenedToday = true
			break
		}
	}
	return MorningGreetingCandidate(now, f)
}
