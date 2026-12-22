package event

import (
	"encoding/json"
	"testing"
)

func TestEnvelopeRoundTrip(t *testing.T) {
	sent, err := New("indexer", MsgIngested, Messages{ChatID: -100123, MsgIDs: []int64{1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(sent)
	if err != nil {
		t.Fatal(err)
	}
	var got Envelope
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	body, err := Decode[Messages](got)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID == "" || got.Type != MsgIngested || body.ChatID != -100123 || len(body.MsgIDs) != 2 {
		t.Errorf("got %+v with %+v", got, body)
	}
}

func TestDecodeRefusesAnotherVersion(t *testing.T) {
	if _, err := Decode[Messages](Envelope{V: 2, Payload: []byte(`{}`)}); err == nil {
		t.Error("version 2 was accepted")
	}
}
