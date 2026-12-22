package hot

import "testing"

func TestChooseKeepsItDiverse(t *testing.T) {
	items := []Item{
		{ChatID: 1, MsgID: 1, Score: 9}, {ChatID: 1, MsgID: 2, Score: 8}, {ChatID: 1, MsgID: 3, Score: 7},
		{ChatID: 1, MsgID: 4, Score: 6}, // The fourth of one chat.
		{ChatID: 2, MsgID: 5, Score: 5, topicID: 7}, {ChatID: 3, MsgID: 6, Score: 4, topicID: 7},
		{ChatID: 4, MsgID: 7, Score: 3, topicID: 7}, // The third of one topic.
		{ChatID: 4, MsgID: 8, Score: 2}, {ChatID: 5, MsgID: 9, Score: 1},
	}
	var got []int64
	for i, item := range choose(items, 6) {
		if item.Rank != i+1 {
			t.Errorf("rank %d at place %d", item.Rank, i)
		}
		got = append(got, item.MsgID)
	}
	want := []int64{1, 2, 3, 5, 6, 8}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestScorePrefersPeopleToViews(t *testing.T) {
	discussion := Features{Msgs: 30, Authors: 12, Replies: 25, Chats: 1}
	post := Features{Msgs: 1, Authors: 1, Views: 50000, Chats: 1}
	if discussion.score() <= post.score() {
		t.Errorf("discussion %.2f, post %.2f", discussion.score(), post.score())
	}
}
