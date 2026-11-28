package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	mrand "math/rand/v2"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// ---- a test "user" that sees only the screen and presses the five keys ----

var ansiRE = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

type user struct {
	t      *testing.T
	frames chan []string // the screen, handed over whenever the app waits for a key
	keys   chan key
	done   chan struct{}
	cur    []string
	watch  func(lines []string) // called for every screen the app waits on
}

// session runs fn on an app whose keys come from the returned user.
func session(t *testing.T, rnd io.Reader, fn func(a *app)) *user {
	t.Helper()
	u := &user{t: t, frames: make(chan []string), keys: make(chan key), done: make(chan struct{})}
	var last []string
	a := &app{rnd: rnd}
	a.draw = func(lines []string) {
		last = nil
		for _, l := range lines {
			last = append(last, ansiRE.ReplaceAllString(l, ""))
		}
		// 80x25 text mode: the cursor ends up below the last line, and the
		// last column is left alone so that nothing wraps.
		if len(last) > 24 {
			t.Errorf("screen has %d lines:\n%s", len(last), strings.Join(last, "\n"))
		}
		for _, l := range last {
			if len(l) > 79 {
				t.Errorf("line is %d columns wide: %q", len(l), l)
			}
		}
	}
	a.key = func() key {
		u.frames <- last
		return <-u.keys
	}
	go func() {
		defer close(u.done)
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(quit); !ok {
					panic(r)
				}
			}
		}()
		fn(a)
	}()
	return u
}

func (u *user) screen() []string {
	u.t.Helper()
	if u.cur == nil {
		select {
		case u.cur = <-u.frames:
			if u.watch != nil {
				u.watch(u.cur)
			}
		case <-u.done:
			u.t.Fatal("the app finished while the test expected another screen")
		case <-time.After(20 * time.Second):
			u.t.Fatal("timed out waiting for the app")
		}
	}
	return u.cur
}

func (u *user) text() string { u.t.Helper(); return strings.Join(u.screen(), "\n") }

func (u *user) press(k key) {
	u.t.Helper()
	u.screen()
	u.keys <- k
	u.cur = nil
}

func (u *user) expect(subs ...string) {
	u.t.Helper()
	for _, s := range subs {
		if !strings.Contains(u.text(), s) {
			u.t.Fatalf("expected %q on screen:\n%s", s, u.text())
		}
	}
}

// finish waits for the app function to return.
func (u *user) finish() {
	u.t.Helper()
	select {
	case <-u.done:
	case f := <-u.frames:
		u.t.Fatalf("the app still waits for a key:\n%s", strings.Join(f, "\n"))
	case <-time.After(20 * time.Second):
		u.t.Fatal("timed out waiting for the app to finish")
	}
}

// quit ends a session that would otherwise wait for keys forever.
func (u *user) quit() { u.t.Helper(); u.press(keyQuit); u.finish() }

// readGrid parses the on-screen keyboard: the labels of all cells and the
// position of the cursor.
func readGrid(t *testing.T, lines []string) (cells [][]string, curR, curC int) {
	t.Helper()
	curR, curC = -1, -1
	inside := false
	for _, l := range lines {
		if strings.HasPrefix(l, "    +-") {
			inside = !inside
			continue
		}
		if !inside {
			continue
		}
		body := strings.TrimSuffix(strings.TrimPrefix(l, "    |"), "|")
		if len(body)%cellWidth != 0 || len(body)+6 != len(l) {
			t.Fatalf("malformed grid row %q", l)
		}
		var row []string
		for i := 0; i < len(body); i += cellWidth {
			c := strings.TrimSpace(body[i : i+cellWidth])
			if len(c) >= 3 && c[0] == '[' && c[len(c)-1] == ']' {
				if curR >= 0 {
					t.Fatalf("two cursors on screen:\n%s", strings.Join(lines, "\n"))
				}
				curR, curC = len(cells), len(row)
				c = c[1 : len(c)-1]
			}
			row = append(row, c)
		}
		cells = append(cells, row)
	}
	if len(cells) == 0 || curR < 0 {
		t.Fatalf("no on-screen keyboard found:\n%s", strings.Join(lines, "\n"))
	}
	return
}

// step returns the key that brings cur closer to target on a ring of size n.
func step(cur, target, n int, fwd, back key) key {
	if (target-cur+n)%n <= n/2 {
		return fwd
	}
	return back
}

// pick selects the cell with the given label, moving the way a person would:
// along the shorter way round, crossing the edge of the grid when that is shorter.
func (u *user) pick(label string) {
	u.t.Helper()
	for {
		cells, r, c := readGrid(u.t, u.screen())
		tr, tc := -1, -1
		for i, row := range cells {
			for j, l := range row {
				if l == label {
					if tr >= 0 {
						u.t.Fatalf("label %q is on screen twice", label)
					}
					tr, tc = i, j
				}
			}
		}
		switch {
		case tr < 0:
			u.t.Fatalf("label %q is not on the keyboard:\n%s", label, u.text())
		case tr != r:
			u.press(step(r, tr, len(cells), keyDown, keyUp))
		case tc != c:
			u.press(step(c, tc, len(cells[0]), keyRight, keyLeft))
		default:
			u.press(keyEnter)
			return
		}
	}
}

// choose selects the option of a vertical list that contains sub.
func (u *user) choose(sub string) {
	u.t.Helper()
	for {
		lines := u.screen()
		sel := -1
		for i, l := range lines {
			if strings.HasPrefix(l, "  > ") {
				sel = i
			}
		}
		if sel < 0 {
			u.t.Fatalf("no list on screen (looking for %q):\n%s", sub, u.text())
		}
		lo, hi := sel, sel
		for lo > 0 && lines[lo-1] != "" {
			lo--
		}
		for hi+1 < len(lines) && lines[hi+1] != "" {
			hi++
		}
		target := -1
		for i := lo; i <= hi; i++ {
			if strings.Contains(lines[i], sub) {
				target = i
			}
		}
		switch {
		case target < 0:
			u.t.Fatalf("no option %q:\n%s", sub, u.text())
		case target > sel:
			u.press(keyDown)
		case target < sel:
			u.press(keyUp)
		default:
			u.press(keyEnter)
			return
		}
	}
}

var rowSplit = regexp.MustCompile(` {2,}`)

// chooseRow selects an option of a one-line list.
func (u *user) chooseRow(label string) {
	u.t.Helper()
	const prefix = "Left/Right + Enter:"
	for {
		var items []string
		for _, l := range u.screen() {
			if strings.HasPrefix(l, prefix) {
				items = rowSplit.Split(strings.TrimSpace(strings.TrimPrefix(l, prefix)), -1)
			}
		}
		sel, target := -1, -1
		for i, it := range items {
			if strings.HasPrefix(it, "[") {
				sel, it = i, strings.Trim(it, "[]")
			}
			if it == label {
				target = i
			}
		}
		switch {
		case sel < 0 || target < 0:
			u.t.Fatalf("no one-line list with %q:\n%s", label, u.text())
		case target > sel:
			u.press(keyRight)
		case target < sel:
			u.press(keyLeft)
		default:
			u.press(keyEnter)
			return
		}
	}
}

var wordNoRE = regexp.MustCompile(`(?m)^Word #(\d+)$`)

// askedWord returns the number of the word the screen asks for.
func (u *user) askedWord() (number int) {
	u.t.Helper()
	m := wordNoRE.FindStringSubmatch(u.text())
	if m == nil {
		u.t.Fatalf("the screen does not ask for a word:\n%s", u.text())
	}
	number, _ = strconv.Atoi(m[1])
	return
}

func wordLabels(w string) []string {
	var out []string
	for _, c := range entryKey(w) {
		if string(c) == endMark {
			out = append(out, lblEnd)
		} else {
			out = append(out, string(c))
		}
	}
	return out
}

func passLabel(c byte) string {
	if c == ' ' {
		return lblSpace
	}
	return string(c)
}

// enterPhrase goes from the "how many words" screen to the end of the last
// word and returns the order in which the words were asked for.
func (u *user) enterPhrase(words []string) (order []int) {
	u.t.Helper()
	u.choose(fmt.Sprintf("%d words", len(words)))
	for range words {
		n := u.askedWord()
		if n < 1 || n > len(words) || slices.Contains(order, n) {
			u.t.Fatalf("asked for word #%d after %v", n, order)
		}
		if strings.Contains(u.text(), "entered") {
			u.t.Fatalf("a progress counter is shown:\n%s", u.text())
		}
		order = append(order, n)
		for _, l := range wordLabels(words[n-1]) {
			u.pick(l)
		}
		u.expect("    "+words[n-1], fmt.Sprintf("Is this word #%d of your backup?", n))
		u.choose("Yes")
	}
	return order
}

func (u *user) enterPassphrase(pass string) {
	u.t.Helper()
	u.expect("checksum OK")
	if pass == "" {
		u.choose("No passphrase")
		return
	}
	u.choose("Yes, enter it")
	for i := 0; i < len(pass); i++ {
		last := "(none)"
		if i > 0 {
			last = passLabel(pass[i-1])
		}
		u.expect("Last character selected:  " + last)
		if strings.Contains(u.text(), "character"+"s") {
			u.t.Fatalf("the length of the passphrase is shown:\n%s", u.text())
		}
		u.pick(passLabel(pass[i]))
	}
	u.pick(lblDone)
}

func testRand(seed byte) io.Reader { return mrand.NewChaCha8([32]byte{seed}) }

// ---- the keyboard itself ----

func TestGridRotationIsUniform(t *testing.T) {
	for _, g := range []grid{wordGrid, passGrid} {
		n := len(g.labels)
		if n != g.rows()*g.cols || g.center() >= n {
			t.Fatalf("grid of %d cells with %d columns", n, g.cols)
		}
		seen := map[string]bool{}
		for _, l := range g.labels {
			if seen[l] || l == "" || len(l) > 3 {
				t.Errorf("bad or duplicate label %q", l)
			}
			seen[l] = true
		}
		// For every symbol the map rotation -> cell is a bijection: with a
		// uniform rotation the symbol is equally likely to be in any cell.
		for sym := 0; sym < n; sym++ {
			cells := map[int]bool{}
			for shift := 0; shift < n; shift++ {
				for pos := 0; pos < n; pos++ {
					if g.at(pos, shift) == sym {
						cells[pos] = true
					}
				}
			}
			if len(cells) != n {
				t.Fatalf("symbol %q reaches only %d of %d cells", g.labels[sym], len(cells), n)
			}
		}
		// and what is drawn is what at() says
		for _, shift := range []int{0, 1, n / 2, n - 1} {
			for _, cur := range []int{0, g.center(), n - 1} {
				cells, r, c := readGrid(t, stripLines(g.render(shift, cur)))
				if r*g.cols+c != cur || len(cells) != g.rows() {
					t.Fatalf("cursor drawn at %d,%d, want cell %d", r, c, cur)
				}
				for pos := 0; pos < n; pos++ {
					if cells[pos/g.cols][pos%g.cols] != g.labels[g.at(pos, shift)] {
						t.Fatalf("shift %d: cell %d shows %q", shift, pos, cells[pos/g.cols][pos%g.cols])
					}
				}
			}
		}
	}
	if len(wordGrid.labels) != 28 || len(passGrid.labels) != 98 {
		t.Errorf("grids have %d and %d cells", len(wordGrid.labels), len(passGrid.labels))
	}
	// the passphrase keyboard offers exactly printable ASCII
	var chars []byte
	for _, l := range passGrid.labels {
		switch {
		case l == lblSpace:
			chars = append(chars, ' ')
		case len(l) == 1:
			chars = append(chars, l[0])
		}
	}
	for c := byte(0x20); c <= 0x7e; c++ {
		if bytes.Count(chars, []byte{c}) != 1 {
			t.Errorf("character %q is offered %d times", c, bytes.Count(chars, []byte{c}))
		}
	}
	if len(chars) != 95 {
		t.Errorf("%d characters offered", len(chars))
	}
}

func stripLines(lines []string) []string {
	var out []string
	for _, l := range lines {
		out = append(out, ansiRE.ReplaceAllString(l, ""))
	}
	return out
}

func TestGridMoveWraps(t *testing.T) {
	g := wordGrid // 4 rows of 7
	for from, want := range map[int][4]int{
		0:  {21, 7, 6, 1}, // up, down, left, right
		6:  {27, 13, 5, 0},
		27: {20, 6, 26, 21},
		10: {3, 17, 9, 11},
	} {
		for i, k := range []key{keyUp, keyDown, keyLeft, keyRight} {
			if got := g.move(from, k); got != want[i] {
				t.Errorf("move(%d, key %d) = %d, want %d", from, k, got, want[i])
			}
		}
		if g.move(from, keyEnter) != from || g.move(from, keyNone) != from {
			t.Errorf("a non-arrow key moved the cursor")
		}
	}
}

func TestRandIntn(t *testing.T) {
	// Feed every byte value exactly once (in a scrambled order): every result
	// must then come up exactly equally often, with the rejected values skipped.
	stream := make([]byte, 256)
	for i := range stream {
		stream[i] = byte(i*77 + 13)
	}
	for _, n := range []int{1, 2, 3, 5, 12, 24, 28, 98, 255, 256} {
		limit := 256 - 256%n
		rd := bytes.NewReader(stream)
		counts := make([]int, n)
		for i := 0; i < limit; i++ {
			counts[randIntn(rd, n)]++
		}
		for v, c := range counts {
			if c != limit/n {
				t.Fatalf("n=%d: value %d came up %d times, want %d", n, v, c, limit/n)
			}
		}
	}
	if got := randIntn(bytes.NewReader([]byte{255, 252, 5}), 28); got != 5 {
		t.Errorf("values above the limit were not rejected: got %d", got)
	}
	for _, bad := range []func(){
		func() { randIntn(bytes.NewReader(nil), 5) }, // generator failure must not go unnoticed
		func() { randIntn(rand.Reader, 0) },
		func() { randIntn(rand.Reader, 257) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Error("expected a panic")
				}
			}()
			bad()
		}()
	}
}

func TestRandPerm(t *testing.T) {
	// n = 4 takes three draws (ranges 4, 3, 2). Going through every outcome
	// of the draws must give every one of the 24 permutations exactly once.
	seen := map[string]bool{}
	for a := 0; a < 4; a++ {
		for b := 0; b < 3; b++ {
			for c := 0; c < 2; c++ {
				p := randPerm(bytes.NewReader([]byte{byte(a), byte(b), byte(c)}), 4)
				seen[fmt.Sprint(p)] = true
			}
		}
	}
	if len(seen) != 24 {
		t.Errorf("%d distinct permutations of 4, want 24", len(seen))
	}
	for _, n := range wordCounts {
		p := randPerm(testRand(byte(n)), n)
		hit := make([]bool, n)
		for _, v := range p {
			if v < 0 || v >= n || hit[v] {
				t.Fatalf("not a permutation: %v", p)
			}
			hit[v] = true
		}
	}
}

func TestKeyParser(t *testing.T) {
	parse := func(s string) (out []key) {
		var p keyParser
		for i := 0; i < len(s); i++ {
			if k := p.feed(s[i]); k != keyNone {
				out = append(out, k)
			}
		}
		return
	}
	for in, want := range map[string][]key{
		"\x1b[A\x1b[B\x1b[C\x1b[D": {keyUp, keyDown, keyRight, keyLeft},
		"\x1bOA\x1bOB\x1bOC\x1bOD": {keyUp, keyDown, keyRight, keyLeft},
		"\r\n":                     {keyEnter, keyEnter},
		"\x1b[1;5A":                {keyUp},             // arrow with a modifier
		"\x1b[[A\x1b[B":            {keyDown},           // F1 on the Linux console, then Down
		"\x1b[3~\x1b[5~\x1b[2~":    nil,                 // Delete, PageUp, Insert
		"\x1b\x1b[C":               {keyRight},          // stray ESC
		"\x1b\r":                   {keyEnter},          // ESC, then Enter
		"\x1bx\x1b[D":              {keyLeft},           // Alt+x, then Left
		"abandon about\x7f\x08\t ": nil,                 // typing does nothing
		"A\x1b[AB\x1b[BC":          {keyUp, keyDown},    // the letters A, B, C are not arrows
		"q\rw\x1b[De":              {keyEnter, keyLeft}, // keys in between are dropped
		"[A[B]~;1":                 nil,                 // no ESC, no key
		"\x1b[\x01A\r":             {keyEnter},          // broken sequence
		"0123456789\r":             {keyEnter},          // digits do nothing
		"\x1b[200~secret\x1b[201~": nil,                 // bracketed paste
		"\x1bOP\x1bOQ":             nil,                 // F1, F2 on other terminals
		"\x1b[H\x1b[F":             nil,                 // Home, End
		"\x1b[A\x1b[A\x1b[A":       {keyUp, keyUp, keyUp},
		"\x1b[\x1b[A\x1b[B":        {keyUp, keyDown},    // Alt+[ leaves ESC [ unfinished: the next arrow still counts
		"\x1bO\x1b[C\x1bO\x1bOD":   {keyRight, keyLeft}, // the same for an unfinished ESC O
		"\x1b[1;\x1b\r":            {keyEnter},          // ESC inside a sequence, then Enter
	} {
		if got := parse(in); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("parse(%q) = %v, want %v", in, got, want)
		}
	}
	// no single byte other than CR and LF is a key
	for b := 0; b < 256; b++ {
		var p keyParser
		if k := p.feed(byte(b)); (k != keyNone) != (b == '\r' || b == '\n') {
			t.Errorf("byte %#x gives key %d", b, k)
		}
	}

	dev := &console{in: strings.NewReader("x\x1b[Bq\r")}
	if a, b, c := dev.next(), dev.next(), dev.next(); a != keyDown || b != keyEnter || c != keyQuit {
		t.Errorf("console keys: %d %d %d", a, b, c)
	}
	if k := (&console{in: strings.NewReader("\x03\r")}).next(); k != keyQuit {
		t.Errorf("Ctrl+C in dev mode: key %d", k)
	}
	if k := (&console{in: strings.NewReader("\x03\r"), pid1: true}).next(); k != keyEnter {
		t.Errorf("Ctrl+C as PID 1 must be ignored: key %d", k)
	}
}

// ---- entering words ----

func TestEntryKeys(t *testing.T) {
	if len(wordByKey) != 2048 {
		t.Fatalf("%d entry keys", len(wordByKey))
	}
	for _, w := range wordlist {
		if wordByKey[entryKey(w)] != w {
			t.Errorf("entry key of %q leads to %q", w, wordByKey[entryKey(w)])
		}
		if labels := wordLabels(w); len(labels) != 4 {
			t.Errorf("%q takes %d selections", w, len(labels))
		}
		for n := 1; n <= min(len(w), 4); n++ {
			if !wordPrefix[w[:n]] {
				t.Errorf("prefix %q missing", w[:n])
			}
		}
	}
	for _, bad := range []string{"", "qx", "abcd", "zzzz", "abandon", "ab."} {
		if wordPrefix[bad] {
			t.Errorf("%q accepted as a prefix", bad)
		}
	}
	if wordByKey["act."] != "act" || wordByKey["acti"] != "action" || wordByKey["aban"] != "abandon" {
		t.Error("entry key lookup")
	}
}

// Every word of the wordlist can be entered, and comes out as itself.
func TestEnterEveryWord(t *testing.T) {
	var got []string
	u := session(t, testRand(1), func(a *app) {
		for i := range wordlist {
			w, ok := a.askWord(i % 24)
			if !ok {
				t.Error("word entry aborted")
			}
			got = append(got, w)
		}
	})
	shifts := map[string]bool{}
	for i, w := range wordlist {
		if n := u.askedWord(); n != i%24+1 {
			t.Fatalf("asked for word #%d", n)
		}
		for _, l := range wordLabels(w) {
			cells, _, _ := readGrid(t, u.screen())
			shifts[strings.Join(cells[0], "")] = true
			u.pick(l)
		}
		u.expect("    " + w)
		u.choose("Yes")
	}
	u.finish()
	if strings.Join(got, " ") != strings.Join(wordlist, " ") {
		t.Error("entered words differ from the wordlist")
	}
	if len(shifts) != len(wordGrid.labels) {
		t.Errorf("saw %d of %d rotations in %d selections", len(shifts), len(wordGrid.labels), 4*len(wordlist))
	}
}

func TestWordEntryCorrections(t *testing.T) {
	var word string
	var ok bool
	u := session(t, testRand(2), func(a *app) { word, ok = a.askWord(6) })
	u.expect("Word #7\n", "Letters:  _ _ _ _", "find word #7 in your backup")

	u.pick("q")
	u.expect("Letters:  q _ _ _")
	u.pick("x")
	u.expect(`No BIP39 word starts with "qx"`, "Letters:  q _ _ _")
	u.pick(lblEnd)
	u.expect("END is only for a complete 3-letter word", "Letters:  q _ _ _")
	u.pick(lblDel)
	u.expect("Letters:  _ _ _ _")
	if strings.Contains(u.text(), "END is only") {
		t.Error("stale message")
	}
	u.pick(lblDel) // nothing to remove
	u.expect("Letters:  _ _ _ _")
	u.pick(lblEnd)
	u.expect("END is only")

	for _, l := range []string{"a", "c", "t", lblEnd} {
		u.pick(l)
	}
	u.expect("    act", "Is this word #7 of your backup?")
	u.choose("No, enter word #7 again")
	u.expect("Letters:  _ _ _ _")

	for _, l := range []string{"a", "c", "t", "i"} {
		u.pick(l)
	}
	u.expect("    action")
	// the list wraps around and ignores Left/Right as extra arrows only
	u.press(keyUp)
	u.press(keyDown)
	u.choose("Yes")
	u.finish()
	if word != "action" || !ok {
		t.Errorf("got %q, %v", word, ok)
	}

	u = session(t, testRand(3), func(a *app) { word, ok = a.askWord(0) })
	for _, l := range wordLabels("zoo") {
		u.pick(l)
	}
	u.choose("Start over")
	u.finish()
	if ok {
		t.Error("start over not reported")
	}
}

func TestChecksumMismatchStartsOver(t *testing.T) {
	u := session(t, testRand(4), func(a *app) { a.askWords() })
	wrong := strings.Fields(strings.Repeat("abandon ", 12))
	first := u.enterPhrase(wrong)
	u.expect("The checksum does not match", "Press Enter to start over")
	if strings.Contains(u.text(), "abandon") {
		t.Error("a word is shown on the mismatch screen")
	}
	u.press(keyUp) // only Enter continues
	u.expect("The checksum does not match")
	u.press(keyEnter)
	u.expect("How many words does the seed phrase have?")

	// the second attempt asks in a different order
	second := u.enterPhrase(strings.Fields(ktMnemonic))
	if fmt.Sprint(first) == fmt.Sprint(second) {
		t.Errorf("same order twice: %v", first)
	}
	u.finish()
}

// ---- whole sessions ----

type refVector struct {
	Mnemonic   string
	Passphrase string
	Seed       string
	Addresses  map[string]string
}

func loadVectors(t *testing.T) []refVector {
	t.Helper()
	var v []refVector
	if err := json.Unmarshal([]byte(readFile(t, "crosscheck.json")), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// A user who sees only the screen enters phrases of every length with
// passphrases full of punctuation; the addresses must match the reference.
func TestSessionMatchesReference(t *testing.T) {
	vectors := loadVectors(t)
	picked := vectors[:2]
	lengths := map[int]bool{}
	for _, v := range vectors[2:] {
		if n := len(strings.Fields(v.Mnemonic)); !lengths[n] && v.Passphrase != "" {
			lengths[n] = true
			picked = append(picked, v)
		}
	}
	if len(picked) != 7 {
		t.Fatalf("picked %d vectors", len(picked))
	}
	for i, v := range picked {
		var entries []entry
		var summary string
		u := session(t, testRand(byte(10+i)), func(a *app) { entries, summary = a.askSeed() })
		words := strings.Fields(v.Mnemonic)
		u.enterPhrase(words)
		u.enterPassphrase(v.Passphrase)
		want := "Passphrase: none."
		if v.Passphrase != "" {
			want = "Passphrase: yes."
		}
		u.expect(fmt.Sprintf("Seed phrase: %d words, checksum OK.", len(words)), want)
		// Nothing about the passphrase beyond the fact that there is one:
		// no note about it, and the only number below the title line is the
		// word count.
		below := strings.Join(u.screen()[1:], "\n")
		if nums := regexp.MustCompile(`\d+`).FindAllString(below, -1); strings.Contains(below, "character") ||
			strings.Contains(below, "space") || len(nums) != 1 || nums[0] != strconv.Itoa(len(words)) {
			t.Errorf("the screen says more about the passphrase than that it exists:\n%s", below)
		}
		u.choose("Derive addresses")
		u.finish()

		if !strings.Contains(summary, want) {
			t.Errorf("summary %q", summary)
		}
		compared := 0
		for _, e := range entries {
			if ref, ok := v.Addresses[e.path]; ok {
				compared++
				if e.addr != ref {
					t.Errorf("%q / %q %s: got %s, want %s", v.Mnemonic, v.Passphrase, e.path, e.addr, ref)
				}
			}
		}
		if compared != len(v.Addresses) {
			t.Errorf("compared %d of %d reference addresses", compared, len(v.Addresses))
		}
	}
}

// At no point is more than one word of the phrase on the screen, and the
// passphrase is never shown beyond its last character.
func TestScreenNeverShowsTheSecret(t *testing.T) {
	const pass = "TREZOR"
	words := strings.Fields("legal winner thank year wave sausage worth useful legal winner thank yellow")
	var summary string
	u := session(t, testRand(42), func(a *app) { _, summary = a.askSeed() })

	wordRE := regexp.MustCompile(`[a-z]+`)
	inPhrase := map[string]bool{}
	for _, w := range words {
		inPhrase[w] = true
	}
	screens, withWord := 0, 0
	inPass := false
	u.watch = func(lines []string) {
		screens++
		text := strings.Join(lines, "\n")
		visible := map[string]bool{}
		for _, tok := range wordRE.FindAllString(text, -1) {
			if inPhrase[tok] {
				visible[tok] = true
			}
		}
		if len(visible) > 1 {
			t.Errorf("%d words of the phrase on one screen:\n%s", len(visible), text)
		}
		withWord += len(visible)
		if inPass {
			for i := 0; i+2 <= len(pass); i++ {
				if strings.Contains(text, pass[i:i+2]) {
					t.Errorf("two characters of the passphrase (%q) on one screen:\n%s", pass[i:i+2], text)
				}
			}
		}
	}

	order := u.enterPhrase(words)
	if withWord != len(words) {
		// each word is visible exactly once: on its own confirmation screen
		t.Errorf("phrase words were visible on %d screens, want %d", withWord, len(words))
	}
	inPass = true
	u.enterPassphrase(pass)
	inPass = false
	u.expect("Passphrase: yes.")
	u.choose("Derive addresses")
	u.finish()
	if !strings.Contains(summary, "12 words") || screens < 100 {
		t.Errorf("summary %q after %d screens", summary, screens)
	}

	sorted := true
	for i, n := range order {
		sorted = sorted && n == i+1
	}
	if sorted {
		t.Errorf("words were asked for in their natural order: %v", order)
	}
}

func TestPassphraseEditing(t *testing.T) {
	var pass string
	var restart bool
	u := session(t, testRand(5), func(a *app) { pass, restart = a.askPassphrase(12) })
	u.expect("Seed phrase: 12 words, checksum OK", "Does this wallet use a BIP39 passphrase")
	u.choose("Yes, enter it")
	u.expect("Last character selected:  (none)")
	u.pick(lblDel) // nothing to remove
	u.expect("Last character selected:  (none)")
	for _, c := range []byte(" a[") {
		u.pick(passLabel(c))
	}
	u.expect("Last character selected:  [")
	u.pick("x")
	u.expect("Last character selected:  x")
	u.pick(lblDel)
	u.expect("Last character selected:  [")
	u.pick("]")
	u.pick(lblSpace)
	u.expect("Last character selected:  SP")
	u.pick(lblDone)
	u.finish()
	if pass != " a[] " || restart {
		t.Errorf("got %q, restart=%v", pass, restart)
	}

	u = session(t, testRand(6), func(a *app) { pass, restart = a.askPassphrase(24) })
	u.choose("No passphrase")
	u.finish()
	if pass != "" || restart {
		t.Errorf("no passphrase: got %q, restart=%v", pass, restart)
	}

	u = session(t, testRand(7), func(a *app) { pass, restart = a.askPassphrase(24) })
	u.choose("Yes, enter it")
	u.pick("Z")
	u.pick(lblReset)
	u.finish()
	if pass != "" || !restart {
		t.Errorf("RST: got %q, restart=%v", pass, restart)
	}
}

// The steps after the passphrase: enter it again, start over, derive.
func TestSeedFlowChoices(t *testing.T) {
	v := loadVectors(t)[1] // "abandon ... about" with TREZOR
	var entries []entry
	u := session(t, testRand(8), func(a *app) { entries, _ = a.askSeed() })
	words := strings.Fields(v.Mnemonic)

	u.enterPhrase(words)
	u.enterPassphrase("wrong")
	u.expect("Passphrase: yes.")
	u.choose("Start over with a new seed phrase")
	u.expect("How many words")

	u.enterPhrase(words)
	u.enterPassphrase("")
	u.expect("Passphrase: none.")
	u.choose("Enter the passphrase again")
	u.enterPassphrase("X")
	u.expect("Passphrase: yes.")
	u.choose("Enter the passphrase again")
	u.enterPassphrase(v.Passphrase)
	u.expect("Passphrase: yes.")
	u.choose("Derive addresses")
	u.finish()
	for _, e := range entries {
		if ref, ok := v.Addresses[e.path]; ok && e.addr != ref {
			t.Errorf("%s: got %s, want %s", e.path, e.addr, ref)
		}
	}
	if len(entries) == 0 {
		t.Error("no addresses derived")
	}
}

func TestMenu(t *testing.T) {
	entries, err := deriveAll(unhex(t, ktSeed), showCount)
	if err != nil {
		t.Fatal(err)
	}
	const summary = "Seed phrase: 12 words, checksum OK.  Passphrase: yes."
	var again bool
	u := session(t, testRand(9), func(a *app) { again = a.menu(entries, summary) })
	tron, sol := group4("TAyDUYP5rcf56xFwrg8cU1qQwvnWpkeapM"), group4("7zSmbu6gKkb6HB7UDPtHYjwCWuBHU1D4TpNZFm4sndQe")
	u.expect("TRON addresses", summary, tron, group4(ktAddresses["m/44'/195'/1'/0/0"]), "[TRON]")
	if strings.Contains(u.text(), sol) {
		t.Error("Solana address on the TRON page")
	}
	u.chooseRow("Solana")
	u.expect("Solana addresses", summary, sol, group4(ktAddresses["seed[0:32]"]), "[Solana]")
	if strings.Contains(u.text(), tron) {
		t.Error("TRON address on the Solana page")
	}
	u.press(keyUp) // Up/Down move the one-line list as well
	u.expect("[TRON]", "Solana addresses")
	u.chooseRow("TRON")
	u.expect("TRON addresses", tron)
	u.chooseRow("New phrase")
	u.finish()
	if !again {
		t.Error("New phrase must ask for another phrase")
	}

	u = session(t, testRand(9), func(a *app) { again = a.menu(entries, summary) })
	u.chooseRow("Power off")
	u.finish()
	if again {
		t.Error("Power off must end the session")
	}
}

func TestRunDevMode(t *testing.T) {
	u := session(t, rand.Reader, func(a *app) { a.run() })
	u.expect("Self-test       OK (11 known-answer checks)", "DEV MODE", "Randomness      kernel CSPRNG ready",
		"the four arrow keys and Enter", "Press Enter to start.")
	u.press(keyDown) // not Enter: nothing happens
	u.expect("Press Enter to start.")
	u.press(keyEnter)
	u.expect("How many words does the seed phrase have?", "> 12 words", "24 words")
	u.quit()

	// a failing random generator is reported, and the default is to stop
	u = session(t, bytes.NewReader(nil), func(a *app) { a.run() })
	u.expect("WARNING", "random number generator failed", "> Power off", "Continue anyway")
	if strings.Contains(u.text(), "CSPRNG ready") {
		t.Error("randomness reported as ready")
	}
	u.press(keyEnter)
	u.finish()
}
