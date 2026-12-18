package trpc

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The want strings are superjson 2.2.7's output for the same values,
// captured with superjson.serialize in Node.
var at = time.Date(2026, 1, 2, 3, 4, 5, 678_000_000, time.UTC)

func sameJSON(t *testing.T, got []byte, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("got invalid JSON %s: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("bad want %s: %v", want, err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestSuperJSONSerializeMatchesSuperjson(t *testing.T) {
	cases := []struct {
		name string
		in   any
		want string
	}{
		{"root date", at,
			`{"json":"2026-01-02T03:04:05.678Z","meta":{"values":["Date"],"v":1}}`},
		{"nested and escaped keys", map[string]any{
			"a": map[string]any{"b": []any{at, 1}}, "x.y": at, `back\slash`: at, "n": nil, "s": "str"},
			`{"json":{"a":{"b":["2026-01-02T03:04:05.678Z",1]},"x.y":"2026-01-02T03:04:05.678Z","back\\slash":"2026-01-02T03:04:05.678Z","n":null,"s":"str"},` +
				`"meta":{"values":{"a.b.0":["Date"],"x\\.y":["Date"],"back\\\\slash":["Date"]},"v":1}}`},
		{"no dates", map[string]any{"a": 1, "b": []any{true, "x"}},
			`{"json":{"a":1,"b":[true,"x"]}}`},
		{"array root", []time.Time{at},
			`{"json":["2026-01-02T03:04:05.678Z"],"meta":{"values":{"0":["Date"]},"v":1}}`},
		{"batch stream line", []any{1, 0, []any{[]any{map[string]any{"result": map[string]any{"data": struct {
			At time.Time `json:"at"`
		}{at}}}}}},
			`{"json":[1,0,[[{"result":{"data":{"at":"2026-01-02T03:04:05.678Z"}}}]]],"meta":{"values":{"2.0.0.result.data.at":["Date"]},"v":1}}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := SuperJSON.Serialize(c.in)
			if err != nil {
				t.Fatal(err)
			}
			sameJSON(t, got, c.want)
		})
	}
}

type inner struct {
	When *time.Time `json:"when,omitempty"`
}

type Embedded struct {
	Promoted string `json:"promoted"`
}

type session struct {
	Embedded
	ID        string            `json:"id"`
	Created   time.Time         `json:"createdAt"`
	Skipped   string            `json:"-"`
	Empty     string            `json:"empty,omitempty"`
	ZeroTime  time.Time         `json:"zero,omitzero"`
	Count     int64             `json:"count,string"`
	Raw       json.RawMessage   `json:"raw"`
	Blob      []byte            `json:"blob"`
	Inner     inner             `json:"inner"`
	Tags      map[int]time.Time `json:"tags"`
	unexposed int
}

func TestSuperJSONSerializeStructs(t *testing.T) {
	s := session{
		Embedded: Embedded{"p"}, ID: "s1", Created: at, Skipped: "x", Count: 7,
		Raw: json.RawMessage(`{"k":[1]}`), Blob: []byte("hi"),
		Inner: inner{When: &at}, Tags: map[int]time.Time{3: at},
	}
	got, err := SuperJSON.Serialize(&s)
	if err != nil {
		t.Fatal(err)
	}
	sameJSON(t, got, `{"json":{"promoted":"p","id":"s1","createdAt":"2026-01-02T03:04:05.678Z","count":"7","raw":{"k":[1]},"blob":"aGk=",`+
		`"inner":{"when":"2026-01-02T03:04:05.678Z"},"tags":{"3":"2026-01-02T03:04:05.678Z"}},`+
		`"meta":{"values":{"createdAt":["Date"],"inner.when":["Date"],"tags.3":["Date"]},"v":1}}`)

	plain, _ := json.Marshal(s)
	var viaSJ, viaJSON map[string]any
	json.Unmarshal(got, &viaSJ)
	json.Unmarshal(plain, &viaJSON)
	if len(viaSJ["json"].(map[string]any)) != len(viaJSON) {
		t.Fatalf("superjson kept different fields from encoding/json:\n%v\n%v", viaSJ["json"], viaJSON)
	}
}

func TestSuperJSONDeserialize(t *testing.T) {
	type in struct {
		At   time.Time `json:"at"`
		Note *string   `json:"note"`
	}
	raw, err := SuperJSON.Deserialize(json.RawMessage(
		`{"json":{"at":"2026-01-02T03:04:05.678Z","note":null},"meta":{"values":{"at":["Date"],"note":["undefined"]},"v":1}}`))
	if err != nil {
		t.Fatal(err)
	}
	got, err := decodeInput[in](raw)
	if err != nil || !got.At.Equal(at) || got.Note != nil {
		t.Fatalf("decoded %+v, %v", got, err)
	}

	for _, undefined := range []string{
		`{"json":null,"meta":{"values":["undefined"],"v":1}}`,
		`{"meta":{"values":["undefined"],"v":1}}`,
		``,
	} {
		raw, err := SuperJSON.Deserialize(json.RawMessage(undefined))
		if err != nil || len(raw) != 0 {
			t.Errorf("Deserialize(%s) = %s, %v; want no input", undefined, raw, err)
		}
	}

	refs := `{"json":{"a":{"q":1},"b":{"q":1}},"meta":{"referentialEqualities":{"a":["b"]},"v":1}}`
	if raw, err := SuperJSON.Deserialize(json.RawMessage(refs)); err != nil || string(raw) != `{"a":{"q":1},"b":{"q":1}}` {
		t.Errorf("referentialEqualities: %s, %v", raw, err)
	}
}

func TestSuperJSONRejectsOtherTypes(t *testing.T) {
	cases := map[string]string{
		`{"json":{"m":[["k",1]]},"meta":{"values":{"m":["map"]},"v":1}}`:                                   `input at m has type "map"`,
		`{"json":{"n":"10"},"meta":{"values":{"n":["bigint"]},"v":1}}`:                                     `input at n has type "bigint"`,
		`{"json":"10","meta":{"values":["bigint"],"v":1}}`:                                                 `input at the root has type "bigint"`,
		`{"json":{"d":["2026-01-02T03:04:05.678Z"]},"meta":{"values":{"d":["Date",{"0":["set"]}]},"v":1}}`: `input at d.0 has type "set"`,
	}
	for in, want := range cases {
		_, err := SuperJSON.Deserialize(json.RawMessage(in))
		te, ok := err.(*Error)
		if !ok || te.Code != BadRequest || !strings.Contains(te.Message, want) {
			t.Errorf("Deserialize(%s) = %v; want BAD_REQUEST containing %q", in, err, want)
		}
	}
}
