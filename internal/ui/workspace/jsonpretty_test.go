package workspace

import (
	"io"
	"math/rand"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func serialFormatJSON(data []byte, st *JSONFormatterState) string {
	return string(appendFormatJSON(nil, data, st))
}

func randomJSONDoc(r *rand.Rand, min int) []byte {
	var b strings.Builder
	b.Grow(min + 4096)
	var write func(depth int)
	write = func(depth int) {
		switch {
		case depth > 6 || r.Intn(4) == 0:
			switch r.Intn(6) {
			case 0:
				b.WriteString(`"plain string"`)
			case 1:
				b.WriteString(`"esc \" \\ \n é tail"`)
			case 2:
				b.WriteString(`"backslashes \\\\\\\" done"`)
			case 3:
				b.WriteString("-12.5e+7")
			case 4:
				b.WriteString("null")
			default:
				b.WriteString("true")
			}
		case r.Intn(2) == 0:
			if r.Intn(20) == 0 {
				b.WriteString("[ ]")
				return
			}
			b.WriteByte('[')
			n := 1 + r.Intn(4)
			for i := 0; i < n; i++ {
				if i > 0 {
					b.WriteByte(',')
				}
				if r.Intn(5) == 0 {
					b.WriteString("\n  ")
				}
				write(depth + 1)
			}
			b.WriteByte(']')
		default:
			if r.Intn(20) == 0 {
				b.WriteString("{}")
				return
			}
			b.WriteByte('{')
			n := 1 + r.Intn(4)
			for i := 0; i < n; i++ {
				if i > 0 {
					b.WriteByte(',')
				}
				b.WriteString(`"k`)
				b.WriteString(string(rune('a' + r.Intn(26))))
				b.WriteString(`":`)
				if r.Intn(3) == 0 {
					b.WriteByte(' ')
				}
				write(depth + 1)
			}
			b.WriteByte('}')
		}
	}
	b.WriteByte('[')
	for i := 0; b.Len() < min; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		write(0)
	}
	b.WriteByte(']')
	return []byte(b.String())
}

func TestFormatJSONParallelMatchesSerial(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	for iter := 0; iter < 6; iter++ {
		doc := randomJSONDoc(r, jsonParallelMin+r.Intn(1<<20))

		wantState := JSONFormatterState{}
		want := serialFormatJSON(doc, &wantState)

		gotState := JSONFormatterState{}
		got, ok := formatJSONParallel(doc, &gotState)
		if !ok {
			t.Fatalf("iter %d: parallel path declined a %d B document", iter, len(doc))
		}
		if got != want {
			t.Fatalf("iter %d: parallel output differs from serial (len %d vs %d)", iter, len(got), len(want))
		}
		if gotState != wantState {
			t.Fatalf("iter %d: end state %+v, want %+v", iter, gotState, wantState)
		}
	}
}

func TestFormatJSONParallelResumesStreamState(t *testing.T) {
	r := rand.New(rand.NewSource(11))
	doc := randomJSONDoc(r, 3*jsonParallelMin)

	for _, cut := range []int{1, 7777, 1 << 20, jsonParallelMin + 12345} {
		if cut >= len(doc) {
			continue
		}
		wantState := JSONFormatterState{}
		want := serialFormatJSON(doc, &wantState)

		gotState := JSONFormatterState{}
		got := formatJSON(doc[:cut], &gotState) + formatJSON(doc[cut:], &gotState)
		if got != want {
			t.Fatalf("cut %d: streamed output differs from single-shot", cut)
		}
		if gotState != wantState {
			t.Fatalf("cut %d: end state %+v, want %+v", cut, gotState, wantState)
		}
	}
}

func TestFormatJSONParallelEdgeInputs(t *testing.T) {
	pad := strings.Repeat(`{"a":1},`, jsonParallelMin/8)
	cases := []struct {
		name     string
		src      string
		parallel bool
	}{
		{"empty containers", "[" + pad + strings.Repeat("[ ],{ },", 4096) + "0]", true},
		{"one huge string", `["` + strings.Repeat("x", jsonParallelMin) + `\\","tail"]`, true},
		{"escape heavy", `[` + strings.Repeat(`"a\\\"b\n",`, jsonParallelMin/10) + `0]`, true},
		{"whitespace heavy", "[" + strings.Repeat("1 ,\n\t", jsonParallelMin/5) + "2]", true},
		{"not json", strings.Repeat("plain text without structure ", jsonParallelMin/29), true},
		{"truncated", "[" + pad + `{"a":"unterminated`, true},
		{"trailing spaces", "[" + pad + "0]" + strings.Repeat(" ", jsonParallelMin), true},
		{"leading spaces", strings.Repeat(" ", jsonParallelMin) + "[" + pad + "0]", true},
		{"all whitespace", strings.Repeat(" \n\t", jsonParallelMin), false},
		{"deep nesting", strings.Repeat("[", 80) + pad + "1" + strings.Repeat("]", 80), false},
		{"unbalanced close", "[" + pad + "0]]]]", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			data := []byte(c.src)
			wantState := JSONFormatterState{}
			want := serialFormatJSON(data, &wantState)

			gotState := JSONFormatterState{}
			got := formatJSON(data, &gotState)
			if got != want {
				t.Fatalf("output differs from serial (len %d vs %d)", len(got), len(want))
			}
			if gotState != wantState {
				t.Fatalf("end state %+v, want %+v", gotState, wantState)
			}

			checkState := JSONFormatterState{}
			if _, ok := formatJSONParallel(data, &checkState); ok != c.parallel {
				t.Fatalf("parallel path used = %v, want %v", ok, c.parallel)
			}
		})
	}
}

func genNestedArrayJSON(n int) []byte {
	var b strings.Builder
	b.Grow(n + 4096)
	b.WriteByte('[')
	group := 0
	for b.Len() < n {
		if group > 0 {
			b.WriteByte(',')
		}
		g := strconv.Itoa(group)
		b.WriteString(`{"group":` + g + `,"label":"group-` + g + `","meta":{"created":"2024-03-1` + strconv.Itoa(group%10) + `T08:2` + strconv.Itoa(group%6) + `:11Z","tags":["alpha","beta","gamma-` + strconv.Itoa(group%97) + `"],"flags":{"active":true,"beta":false,"score":` + strconv.Itoa(group%1000) + `.` + padZero(strconv.Itoa(group%100), 2) + `}},"rows":[`)
		for r := 0; r < 8; r++ {
			if r > 0 {
				b.WriteByte(',')
			}
			io.WriteString(&b, "{\"id\":"+strconv.Itoa(group*8+r)+",\"name\":\"item-"+strconv.Itoa(group)+"-"+strconv.Itoa(r)+"\",\"email\":\"user"+strconv.Itoa(group*8+r)+"@example.com\",\"path\":[\"a\",\"b\\\"c\",\"d\\\\e\"],\"values\":["+strconv.Itoa(r)+","+strconv.Itoa(r)+"."+strconv.Itoa(group%10)+",null,true],\"nested\":{\"deep\":{\"deeper\":{\"leaf\":\"value-"+strconv.Itoa(group*8+r)+"\"}}}}")
		}
		b.WriteString(`]}`)
		group++
	}
	b.WriteByte(']')
	return []byte(b.String())
}

func benchSizes() []int { return []int{10 << 20, 50 << 20, 100 << 20} }

func timeBest(n int, fn func() int) (time.Duration, int) {
	best := time.Hour
	out := 0
	for i := 0; i < n; i++ {
		runtime.GC()
		t0 := time.Now()
		out = fn()
		if d := time.Since(t0); d < best {
			best = d
		}
	}
	return best, out
}

func jsonReport(t *testing.T, label string, in, out int, d time.Duration) {
	t.Logf("%-10s in=%4dMB out=%4dMB  %10.3fms  %7.0f MB/s",
		label, in>>20, out>>20, float64(d.Nanoseconds())/1e6,
		float64(in)/(1<<20)/d.Seconds())
}

func TestJSONPrettyTiming(t *testing.T) {
	if os.Getenv("RETE_JSONBENCH") == "" {
		t.Skip("set RETE_JSONBENCH=1 to run")
	}
	for _, size := range benchSizes() {
		src := genNestedArrayJSON(size)

		dPar, outLen := timeBest(3, func() int {
			return len(formatJSON(src, &JSONFormatterState{}))
		})
		jsonReport(t, "parallel", len(src), outLen, dPar)

		dSer, _ := timeBest(3, func() int {
			return len(appendFormatJSON(make([]byte, 0, len(src)*3), src, &JSONFormatterState{}))
		})
		jsonReport(t, "serial", len(src), outLen, dSer)

		dAlloc, _ := timeBest(3, func() int {
			b := make([]byte, outLen)
			runtime.KeepAlive(b)
			return len(b)
		})
		jsonReport(t, "alloc only", len(src), outLen, dAlloc)
		os.Stdout.WriteString("\n")
	}
}

func BenchmarkFormatJSON(b *testing.B) {
	for _, size := range benchSizes() {
		src := genNestedArrayJSON(size)
		b.Run(strconv.Itoa(size>>20)+"MB", func(b *testing.B) {
			b.SetBytes(int64(len(src)))
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				out := formatJSON(src, &JSONFormatterState{})
				runtime.KeepAlive(out)
			}
		})
	}
}

func TestJSONFormatterState_StringWithEscape(t *testing.T) {
	state := &JSONFormatterState{}
	got := formatJSON([]byte(`{"k":"a\"b","x":1}`), state)
	if !strings.Contains(got, `"a\"b"`) {
		t.Errorf("escaped quote in string broken: %q", got)
	}
}

func TestJSONFormatterState_StringSplitMidEscape(t *testing.T) {
	doc1 := []byte(`{"k":"a\`)
	doc2 := []byte(`"b","x":1}`)
	state := &JSONFormatterState{}
	a := formatJSON(doc1, state)
	b := formatJSON(doc2, state)
	full := a + b
	if !strings.Contains(full, `"a\"b"`) {
		t.Errorf("escape spanning batches broken: %q", full)
	}
}

func TestIndentWrite(t *testing.T) {
	if got := string(appendIndent(nil, 1)); !strings.Contains(got, "  ") {
		t.Errorf("expected indentation")
	}
	if got := string(appendIndent(nil, 100)); !strings.Contains(got, "  ") {
		t.Errorf("expected indentation even at max depth (capped)")
	}
	if got := appendIndent(nil, -1); len(got) != 0 {
		t.Errorf("expected no indentation for negative")
	}
}

func TestFormatJSON(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		state    *JSONFormatterState
		expected string
	}{
		{
			name:     "simple object",
			input:    `{"a":1}`,
			state:    &JSONFormatterState{},
			expected: "{\n  \"a\": 1\n}",
		},
		{
			name:     "nested object",
			input:    `{"a":{"b":2}}`,
			state:    &JSONFormatterState{},
			expected: "{\n  \"a\": {\n    \"b\": 2\n  }\n}",
		},
		{
			name:     "array",
			input:    `[1, 2]`,
			state:    &JSONFormatterState{},
			expected: "[\n  1,\n  2\n]",
		},
		{
			name:     "empty array",
			input:    `[]`,
			state:    &JSONFormatterState{},
			expected: "[]",
		},
		{
			name:     "empty object",
			input:    `{}`,
			state:    &JSONFormatterState{},
			expected: "{}",
		},
		{
			name:     "string with nested chars",
			input:    `{"key": "value with { and [ and ,"}`,
			state:    &JSONFormatterState{},
			expected: "{\n  \"key\": \"value with { and [ and ,\"\n}",
		},
		{
			name:     "numbers and bools",
			input:    `{"a": 1, "b": true, "c": null}`,
			state:    &JSONFormatterState{},
			expected: "{\n  \"a\": 1,\n  \"b\": true,\n  \"c\": null\n}",
		},
		{
			name:     "unquoted values",
			input:    `{"a": unquoted}`,
			state:    &JSONFormatterState{},
			expected: "{\n  \"a\": unquoted\n}",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := formatJSON([]byte(tc.input), tc.state)
			if result != tc.expected {
				t.Errorf("expected:\n%q\n\ngot:\n%q", tc.expected, result)
			}
		})
	}
}

func TestFormatJSON_DeepNesting(t *testing.T) {

	depth := 65
	input := strings.Repeat("[", depth) + strings.Repeat("]", depth)
	result := formatJSON([]byte(input), &JSONFormatterState{})
	if !strings.Contains(result, "[]") {
		t.Errorf("expected empty array at depth")
	}
}

func TestFormatJSON_StreamingPreservesStateAcrossBatches(t *testing.T) {
	doc := []byte(`{"name":"hello world","count":1234567,"nested":{"a":1,"b":[1,2,3]}}`)
	state := &JSONFormatterState{}
	full := formatJSON(doc, state)

	for _, splitAt := range []int{12, 18, 25, 33, 50} {
		t.Run("split_"+strings.TrimSpace(string(rune('0'+splitAt/10)))+string(rune('0'+splitAt%10)), func(t *testing.T) {
			s := &JSONFormatterState{}
			a := formatJSON(doc[:splitAt], s)
			b := formatJSON(doc[splitAt:], s)
			if a+b != full {
				t.Errorf("split at %d:\n full: %q\n  got: %q", splitAt, full, a+b)
			}
		})
	}
}
