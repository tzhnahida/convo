package convo

import (
	"context"
	"strings"
	"testing"
)

// 2026-12-28：群发送层曾把模型写的第二个 text 静默 continue 掉，
// 导致 12 月 111/159 条群回复只发半句。群仍只占一个气泡，但两句都要在。
func TestSpeakInGroup_MergesSecondTextInsteadOfDroppingIt(t *testing.T) {
	c := &awChatter{out: `{"reply":[{"kind":"text","text":"这题我也不会"},{"kind":"text","text":"等你弄明白了顺便教教我"}],"initiative":"user"}`}
	e, snd := groupSpeakEngine(t, c)
	if err := e.SpeakInGroupSeeing(context.Background(), "group:12345", 12345, "999", "帮我看看这题", ""); err != nil {
		t.Fatalf("SpeakInGroupSeeing: %v", err)
	}
	if len(snd.groupTexts) != 1 {
		t.Fatalf("群一轮应只发一个气泡（含两句），实际发出 %d 条: %#v", len(snd.groupTexts), snd.groupTexts)
	}
	got := snd.groupTexts[0]
	for _, want := range []string{"这题我也不会", "等你弄明白了顺便教教我"} {
		if !strings.Contains(got, want) {
			t.Fatalf("第二句或第一句被丢了，缺 %q: %q", want, got)
		}
	}
	if strings.Contains(got, "\n") {
		t.Fatalf("合并后仍应是同一口气、无换行: %q", got)
	}
	var n int
	if err := e.Store.DB.QueryRow(`SELECT COUNT(*) FROM convo_messages WHERE dir='ai' AND scene_key='group:12345' AND kind='text'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("落库也应是一条合并后的消息，实际 %d 条", n)
	}
}

func TestMergeGroupTextItems_PreservesSinglePositionAndOtherItems(t *testing.T) {
	in := []FrameItem{{Kind: "text", Text: "第一句"}, {Kind: "sticker", StickerID: 7}, {Kind: "text", Text: "  "}, {Kind: "text", Text: "第二句"}}
	out := mergeGroupTextItems(in)
	if len(out) != 2 {
		t.Fatalf("want merged text + sticker, got %#v", out)
	}
	if out[0].Kind != "text" || out[0].Text != "第一句 第二句" {
		t.Fatalf("text merge wrong: %#v", out[0])
	}
	if out[1].Kind != "sticker" || out[1].StickerID != 7 {
		t.Fatalf("sticker should stay after the first text: %#v", out[1])
	}
}
