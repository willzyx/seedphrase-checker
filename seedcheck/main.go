// seedcheck: offline check that a BIP39 seed phrase (+ passphrase) produces
// the expected TRON / Solana address.
//
// In the bootable image this binary is /init: the only process on the
// machine. Run on a normal OS it works as a plain CLI ("dev mode").
//
// The whole tool is driven with five keys: the arrows and Enter. Secrets are
// selected on an on-screen keyboard (osk.go), never typed.
package main

import (
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

const (
	version   = "1.1.0"
	showCount = 5 // addresses derived and listed per scheme
)

const (
	cReset  = "\x1b[0m"
	cBold   = "\x1b[1m"
	cRed    = "\x1b[1;31m"
	cGreen  = "\x1b[1;32m"
	cYellow = "\x1b[1;33m"
	cClear  = "\x1b[H\x1b[2J\x1b[3J"

	cHideCursor = "\x1b[?25l"
	cShowCursor = "\x1b[?25h"
)

// app is the user interface. Keys, screen and randomness are injected so that
// the tests can drive a complete session.
type app struct {
	pid1 bool
	key  func() key           // blocks until a key is pressed
	draw func(lines []string) // replaces the whole screen
	rnd  io.Reader
}

// quit is the panic value that unwinds the UI when dev mode runs out of input.
type quit struct{}

func main() {
	pid1 := os.Getpid() == 1
	if pid1 {
		// Ctrl+Alt+Del must not warm-reboot (RAM would survive); with CAD
		// off the kernel sends SIGINT to init instead, which we ignore.
		syscall.Reboot(syscall.LINUX_REBOOT_CMD_CAD_OFF)
		signal.Ignore(syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT, syscall.SIGTSTP)
	}
	restore := makeRaw(int(os.Stdin.Fd()))
	con := &console{in: os.Stdin, pid1: pid1}
	a := &app{pid1: pid1, key: con.next, draw: drawScreen, rnd: rand.Reader}

	os.Stdout.WriteString(cClear + cHideCursor)
	func() {
		defer func() {
			r := recover()
			if _, ok := r.(quit); r == nil || ok {
				return
			}
			a.draw([]string{"", fmt.Sprintf("%sINTERNAL ERROR: %v%s", cRed, r, cReset), "", "Press Enter to power off."})
			for k := a.key(); k != keyEnter && k != keyQuit; k = a.key() {
			}
		}()
		a.run()
	}()
	os.Stdout.WriteString(cClear + cShowCursor)
	restore()
	a.shutdown()
}

// drawScreen overwrites the screen in place: every line is erased to its end
// and everything below the last line is erased too, so nothing of the
// previous screen is left behind. The console never scrolls.
func drawScreen(lines []string) {
	var b strings.Builder
	b.WriteString("\x1b[H")
	for _, l := range lines {
		b.WriteString(l)
		b.WriteString("\x1b[K\n")
	}
	b.WriteString("\x1b[J")
	os.Stdout.WriteString(b.String())
}

// shutdown powers the machine off. PID 1 never returns.
func (a *app) shutdown() {
	if !a.pid1 {
		return
	}
	fmt.Println("Powering off...")
	time.Sleep(300 * time.Millisecond)
	err := syscall.Reboot(syscall.LINUX_REBOOT_CMD_POWER_OFF)
	fmt.Printf("Power-off failed (%v).\nHold the power button until the machine turns off.\n", err)
	for {
		time.Sleep(time.Hour)
	}
}

// next returns the next key press.
func (a *app) next() key {
	k := a.key()
	if k == keyQuit {
		panic(quit{})
	}
	return k
}

func (a *app) waitEnter() {
	for a.next() != keyEnter {
	}
}

// screen draws the title line followed by body. Every step redraws the whole
// screen, so nothing shown earlier lingers.
func (a *app) screen(subtitle string, body ...string) {
	title := fmt.Sprintf("%sseedcheck %s%s - %s", cBold, version, cReset, subtitle)
	a.draw(append([]string{title}, body...))
}

// choose shows body and a vertical list of options and returns the index of
// the selected one. The list is not shuffled: none of these choices is secret.
func (a *app) choose(subtitle string, body, opts []string, sel int) int {
	for {
		lines := append(append([]string{}, body...), "")
		for i, o := range opts {
			if i == sel {
				lines = append(lines, fmt.Sprintf("  > %s%s%s", cBold, o, cReset))
			} else {
				lines = append(lines, "    "+o)
			}
		}
		lines = append(lines, "", "Up/Down = move, Enter = select.")
		a.screen(subtitle, lines...)
		if sel = stepSel(sel, len(opts), a.next()); sel < 0 {
			return -sel - 1
		}
	}
}

// chooseRow is choose with the options on a single line.
func (a *app) chooseRow(subtitle string, body, opts []string, sel int) int {
	for {
		row := "Left/Right + Enter: "
		for i, o := range opts {
			if i == sel {
				row += fmt.Sprintf(" %s[%s]%s ", cBold, o, cReset)
			} else {
				row += "  " + o + "  "
			}
		}
		a.screen(subtitle, append(append([]string{}, body...), "", row)...)
		if sel = stepSel(sel, len(opts), a.next()); sel < 0 {
			return -sel - 1
		}
	}
}

// stepSel moves a list selection; Enter is reported as -(sel+1).
func stepSel(sel, n int, k key) int {
	switch k {
	case keyUp, keyLeft:
		return (sel + n - 1) % n
	case keyDown, keyRight:
		return (sel + 1) % n
	case keyEnter:
		return -sel - 1
	}
	return sel
}

// pick shows the on-screen keyboard between top and bottom and returns the
// index (into g.labels) of the selected cell. The rotation is drawn anew for
// every call, i.e. for every single selection.
func (a *app) pick(subtitle string, g grid, top, bottom []string) int {
	shift := randIntn(a.rnd, len(g.labels))
	cur := g.center()
	for {
		lines := append(append(append([]string{}, top...), g.render(shift, cur)...), bottom...)
		a.screen(subtitle, lines...)
		k := a.next()
		if k == keyEnter {
			return g.at(cur, shift)
		}
		cur = g.move(cur, k)
	}
}

func (a *app) run() {
	const title = "offline seed phrase -> address check (TRON, Solana)"
	a.screen(title, "", "Starting: self-test and environment check...")

	n, err := selfTest()
	if err != nil {
		a.screen(title, "", fmt.Sprintf("%sSELF-TEST FAILED: %v%s", cRed, err, cReset),
			"Do not use this build. Press Enter to power off.")
		a.waitEnter()
		return
	}
	body := []string{"", fmt.Sprintf("Self-test       %sOK%s (%d known-answer checks)", cGreen, cReset, n)}

	var problems []string
	if a.pid1 {
		var info []string
		info, problems = checkEnvironment()
		body = append(body, info...)
	} else {
		body = append(body, cYellow+"DEV MODE: not running as PID 1 of the offline image.",
			"Do NOT enter a real seed phrase here."+cReset)
	}
	// The on-screen keyboard is only as good as its randomness. getrandom()
	// blocks until the kernel generator is seeded, so getting here means it is.
	// crypto/rand itself never returns an error: if getrandom() failed, the Go
	// runtime would abort the program right here, before any secret is asked
	// for. The error branch is for the readers injected by the tests.
	if _, err := io.ReadFull(a.rnd, make([]byte, 32)); err != nil {
		problems = append(problems, "the kernel random number generator failed: "+err.Error())
	} else {
		body = append(body, "Randomness      kernel CSPRNG ready")
	}

	if len(problems) == 0 {
		body = append(body, "",
			"Controls: the four arrow keys and Enter. No other key is ever needed.",
			"If Enter does nothing, press it again: a USB keyboard takes a second or two",
			"to be detected after boot.",
			"", "Press Enter to start.")
		a.screen(title, body...)
		a.waitEnter()
	} else {
		body = append(body, "", cRed+"WARNING: this environment is NOT what the image is supposed to be:"+cReset)
		for _, p := range problems {
			body = append(body, cRed+"  - "+p+cReset)
		}
		if a.choose(title, body, []string{"Power off", "Continue anyway"}, 0) == 0 {
			return
		}
	}
	for {
		entries, summary := a.askSeed()
		if !a.menu(entries, summary) {
			return
		}
	}
}

// askSeed asks for the phrase and the passphrase and derives all addresses.
// Only public addresses and a secret-free summary leave this function.
func (a *app) askSeed() (entries []entry, summary string) {
	for {
		words := a.askWords()
		for again := true; again; {
			pass, restart := a.askPassphrase(len(words))
			if restart {
				break
			}
			// Of the passphrase the screen only ever says whether there is one.
			passInfo := "none"
			if pass != "" {
				passInfo = "yes"
			}
			summary = fmt.Sprintf("Seed phrase: %d words, checksum OK.  Passphrase: %s.", len(words), passInfo)
			body := []string{"", cGreen + summary + cReset}
			switch a.choose("ready", body, []string{"Derive addresses", "Enter the passphrase again", "Start over with a new seed phrase"}, 0) {
			case 0:
				a.screen("deriving addresses...")
				seed, err := bip39Seed(words, pass)
				if err != nil {
					panic(err)
				}
				entries, err = deriveAll(seed, showCount)
				for i := range seed {
					seed[i] = 0
				}
				if err != nil {
					panic(err)
				}
				return entries, summary
			case 2:
				again = false
			}
		}
	}
}

var wordCounts = []int{12, 15, 18, 21, 24}

// askWords loops until a phrase with a valid checksum has been entered. The
// words are asked for in a random order, and never more than one of them is
// on the screen: there is no screen showing the phrase as a whole.
func (a *app) askWords() []string {
	const sub = "seed phrase"
	for {
		var opts []string
		for _, n := range wordCounts {
			opts = append(opts, fmt.Sprintf("%d words", n))
		}
		n := wordCounts[a.choose(sub, []string{"", "How many words does the seed phrase have?"}, opts, 0)]

		words := make([]string, n)
		complete := true
		for _, idx := range randPerm(a.rnd, n) {
			w, ok := a.askWord(idx)
			if !ok {
				complete = false
				break
			}
			words[idx] = w
		}
		if !complete {
			continue
		}
		if err := checkMnemonic(words); err != nil {
			a.screen(sub, "", cRed+"The checksum does not match: at least one word is wrong, or was entered"+cReset,
				cRed+"under the wrong number."+cReset,
				"", "The words are not shown again. The phrase has to be entered from the start.",
				"", "Press Enter to start over.")
			a.waitEnter()
			continue
		}
		return words
	}
}

var wordHelp = []string{
	"",
	"Arrows = move, Enter = select. Select the first 4 letters of the word;",
	"for a 3-letter word select its letters and then END. DEL = remove a letter.",
	"The letters shift after every selection: look for the letter each time.",
}

// askWord asks for word number idx+1. ok is false if the user chose to start
// the whole phrase over.
func (a *app) askWord(idx int) (word string, ok bool) {
	const sub = "seed phrase"
	head := fmt.Sprintf("%sWord #%d%s", cBold, idx+1, cReset)
	letters, msg := "", ""
	for {
		slots := strings.Split(letters+strings.Repeat("_", 4-len(letters)), "")
		top := []string{"", head,
			fmt.Sprintf("Words are asked in random order: find word #%d in your backup.", idx+1),
			"", "Letters:  " + strings.Join(slots, " "), msg}
		label := wordGrid.labels[a.pick(sub, wordGrid, top, wordHelp)]
		msg = ""
		switch label {
		case lblDel:
			if letters != "" {
				letters = letters[:len(letters)-1]
			}
			continue
		case lblEnd:
			if word = wordByKey[letters+endMark]; word == "" {
				msg = cRed + "END is only for a complete 3-letter word." + cReset
				continue
			}
		default:
			if !wordPrefix[letters+label] {
				msg = fmt.Sprintf("%sNo BIP39 word starts with %q: letter not added.%s", cRed, letters+label, cReset)
				continue
			}
			if letters += label; len(letters) < 4 {
				continue
			}
			word = wordByKey[letters]
		}

		body := []string{"", head, "", "    " + cBold + word + cReset, "",
			fmt.Sprintf("Is this word #%d of your backup?", idx+1)}
		switch a.choose(sub, body, []string{"Yes, next word", fmt.Sprintf("No, enter word #%d again", idx+1), "Start over from the first word"}, 0) {
		case 0:
			return word, true
		case 2:
			return "", false
		}
		letters = ""
	}
}

var passHelp = []string{
	"",
	"Arrows = move, Enter = select. Case matters and every space counts.",
	"SP = space, DEL = remove the last character, OK = finished,",
	"RST = cancel and start over with a new seed phrase.",
}

// askPassphrase asks for the BIP39 passphrase (possibly none). Only the
// character selected last is shown, not even the length so far. restart is
// true if the user chose to start over with a new seed phrase.
func (a *app) askPassphrase(nWords int) (pass string, restart bool) {
	const sub = "passphrase"
	body := []string{"", fmt.Sprintf("%sSeed phrase: %d words, checksum OK%s", cGreen, nWords, cReset),
		"", "Does this wallet use a BIP39 passphrase (an extra \"25th word\")?"}
	if a.choose(sub, body, []string{"No passphrase", "Yes, enter it"}, 0) == 0 {
		return "", false
	}
	var p []byte
	for {
		last := "(none)"
		if len(p) > 0 {
			if last = string(p[len(p)-1]); last == " " {
				last = lblSpace
			}
		}
		top := []string{"", "Last character selected:  " + last, ""}
		switch label := passGrid.labels[a.pick(sub, passGrid, top, passHelp)]; label {
		case lblDone:
			return string(p), false
		case lblReset:
			return "", true
		case lblDel:
			if len(p) > 0 {
				p = p[:len(p)-1]
			}
		case lblSpace:
			p = append(p, ' ')
		default:
			p = append(p, label[0])
		}
	}
}

// menu shows the results. It returns true to enter another phrase, false to power off.
func (a *app) menu(entries []entry, summary string) (again bool) {
	chains := []string{"TRON", "Solana"}
	chain, sel := chains[0], 0
	for {
		sel = a.chooseRow(chain+" addresses", chainLines(entries, summary, chain),
			[]string{chains[0], chains[1], "New phrase", "Power off"}, sel)
		switch sel {
		case 0, 1:
			chain = chains[sel]
		case 2:
			return true
		case 3:
			return false
		}
	}
}

func chainLines(entries []entry, summary, chain string) []string {
	lines := []string{summary}
	last := -1
	for _, e := range entries {
		s := schemes[e.scheme]
		if s.chain != chain {
			continue
		}
		if e.scheme != last {
			if !s.single || !schemes[max(last, 0)].single {
				lines = append(lines, "")
			}
			lines = append(lines, fmt.Sprintf("%s%s  %s%s  (%s)", cBold, s.chain, s.pattern, cReset, s.note))
			last = e.scheme
		}
		if s.single {
			lines = append(lines, "      "+group4(e.addr))
		} else {
			lines = append(lines, fmt.Sprintf("  %2d  %s", e.index, group4(e.addr)))
		}
	}
	return lines
}

// group4 splits an address into space-separated groups of four for reading by eye.
func group4(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i += 4 {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(s[i:min(i+4, len(s))])
	}
	return b.String()
}
