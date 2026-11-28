// seedcheck: offline check that a BIP39 seed phrase (+ passphrase) produces
// the expected TRON / Solana address.
//
// In the bootable image this binary is /init: the only process on the
// machine. Run on a normal OS it works as a plain CLI ("dev mode").
package main

import (
	"bufio"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

const (
	version   = "1.0.0"
	showCount = 5 // addresses derived and listed per scheme
)

const (
	cReset  = "\x1b[0m"
	cBold   = "\x1b[1m"
	cRed    = "\x1b[1;31m"
	cGreen  = "\x1b[1;32m"
	cYellow = "\x1b[1;33m"
	cClear  = "\x1b[H\x1b[2J\x1b[3J"
)

type app struct {
	in   *bufio.Reader
	pid1 bool
}

func main() {
	a := &app{in: bufio.NewReader(os.Stdin), pid1: os.Getpid() == 1}
	if a.pid1 {
		// Ctrl+Alt+Del must not warm-reboot (RAM would survive); with CAD
		// off the kernel sends SIGINT to init instead, which we ignore.
		syscall.Reboot(syscall.LINUX_REBOOT_CMD_CAD_OFF)
		signal.Ignore(syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT, syscall.SIGTSTP)
	}
	func() {
		defer func() {
			if r := recover(); r != nil {
				fmt.Printf("\n%sINTERNAL ERROR: %v%s\nPress Enter to power off.\n", cRed, r, cReset)
				a.readLine()
			}
		}()
		a.run()
	}()
	a.shutdown()
}

// shutdown clears the screen and powers the machine off. PID 1 never returns.
func (a *app) shutdown() {
	fmt.Print(cClear)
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

// readLine reads one line from the console. ok is false on end of input,
// which only happens in dev mode; on the console Ctrl+D is an empty line.
func (a *app) readLine() (line string, ok bool) {
	s, err := a.in.ReadString('\n')
	if err != nil {
		if !a.pid1 {
			return "", false
		}
		time.Sleep(200 * time.Millisecond)
	}
	return strings.TrimRight(s, "\r\n"), true
}

// header clears the screen and prints the title line. Every step starts with
// it, so the console never scrolls and nothing typed earlier lingers.
func (a *app) header(subtitle string) {
	fmt.Print(cClear)
	fmt.Printf("%sseedcheck %s%s - %s\n", cBold, version, cReset, subtitle)
}

func (a *app) run() {
	a.header("offline seed phrase -> address check (TRON, Solana)")
	fmt.Println()

	n, err := selfTest()
	if err != nil {
		fmt.Printf("%sSELF-TEST FAILED: %v%s\nDo not use this build. Press Enter to power off.\n", cRed, err, cReset)
		a.readLine()
		return
	}
	fmt.Printf("Self-test       %sOK%s (%d known-answer checks)\n", cGreen, cReset, n)

	if !a.reportEnvironment() {
		return
	}
	for {
		entries, summary, ok := a.askSeed()
		if !ok || !a.menu(entries, summary) {
			return
		}
	}
}

// reportEnvironment shows what the image can and cannot do. It returns false
// if the user chose not to continue after a warning.
func (a *app) reportEnvironment() bool {
	var problems []string
	if a.pid1 {
		var info []string
		info, problems = checkEnvironment()
		for _, l := range info {
			fmt.Println(l)
		}
	} else {
		fmt.Printf("%sDEV MODE: not running as PID 1 of the offline image.\n"+
			"Do NOT type a real seed phrase here.%s\n", cYellow, cReset)
	}
	if len(problems) == 0 {
		fmt.Println("\nIf Enter does nothing, press it again: a USB keyboard takes a second or two")
		fmt.Print("to be detected after boot.\n\nPress Enter to start. ")
		_, ok := a.readLine()
		return ok
	}
	fmt.Printf("\n%sWARNING: this environment is NOT what the image is supposed to be:%s\n", cRed, cReset)
	for _, p := range problems {
		fmt.Printf("%s  - %s%s\n", cRed, p, cReset)
	}
	fmt.Print("Type \"continue\" to proceed anyway; anything else powers off.\n> ")
	line, _ := a.readLine()
	return strings.TrimSpace(line) == "continue"
}

// askSeed prompts for the phrase and passphrase and derives all addresses.
// Only public addresses and a secret-free summary leave this function.
func (a *app) askSeed() (entries []entry, summary string, ok bool) {
	for {
		words, ok := a.askWords()
		if !ok {
			return nil, "", false
		}
		pass, ok := a.askPassphrase(len(words))
		if !ok {
			return nil, "", false
		}
		passInfo := "none"
		if pass != "" {
			passInfo = fmt.Sprintf("%d characters", len(pass))
		}
		fmt.Printf("Passphrase: %s\n", passInfo)
		if pass != strings.TrimSpace(pass) {
			fmt.Printf("%s  note: the passphrase starts or ends with a space%s\n", cYellow, cReset)
		}

		fmt.Print("\nCheck what you typed above. Enter = derive addresses, r = start over\n> ")
		line, ok := a.readLine()
		if !ok {
			return nil, "", false
		}
		if strings.TrimSpace(line) != "" {
			continue
		}

		a.header("deriving addresses...")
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
		return entries, fmt.Sprintf("Seed phrase: %d words, checksum OK.  Passphrase: %s.", len(words), passInfo), true
	}
}

// askWords loops until a valid BIP39 phrase has been typed.
func (a *app) askWords() (words []string, ok bool) {
	for {
		a.header("enter the seed phrase")
		fmt.Println("\nType the seed phrase (12-24 words separated by spaces), then press Enter.")
		fmt.Println("US keyboard layout. Input is visible; Backspace works, arrow keys do not.")
		fmt.Print("> ")
		line, ok := a.readLine()
		if !ok {
			return nil, false
		}
		words = splitMnemonic(line)
		if len(words) == 0 {
			continue
		}
		var errs []string
		if bad := unknownWords(words); len(bad) > 0 {
			for n, i := range bad {
				if n == 6 {
					errs = append(errs, fmt.Sprintf("... and %d more", len(bad)-n))
					break
				}
				w := printable(words[i])
				msg := fmt.Sprintf("word #%d %q is not in the BIP39 wordlist", i+1, w[:min(len(w), 20)])
				if s := suggestWords(words[i]); len(s) > 0 {
					msg += " (did you mean: " + strings.Join(s, ", ") + "?)"
				}
				errs = append(errs, msg)
			}
		} else if err := checkMnemonic(words); err != nil {
			errs = []string{err.Error()}
		}
		if errs == nil {
			fmt.Printf("%sSeed phrase: %d words, checksum OK%s\n", cGreen, len(words), cReset)
			return words, true
		}
		fmt.Println()
		for _, e := range errs {
			fmt.Printf("%s  %s%s\n", cRed, e, cReset)
		}
		fmt.Print("\nCompare the line above with your backup, then press Enter to type it again. ")
		if _, ok := a.readLine(); !ok {
			return nil, false
		}
	}
}

// askPassphrase loops until a printable-ASCII passphrase (possibly empty) is typed.
func (a *app) askPassphrase(nWords int) (pass string, ok bool) {
	for {
		fmt.Println("\nType the BIP39 passphrase, then press Enter (just Enter if there is none).")
		fmt.Println("Input is visible. Case matters and every space counts.")
		fmt.Print("> ")
		line, ok := a.readLine()
		if !ok {
			return "", false
		}
		if line == printable(line) {
			return line, true
		}
		fmt.Printf("\n%s  The passphrase contains control or non-ASCII characters (arrow keys?).%s\n", cRed, cReset)
		fmt.Print("\nPress Enter to type it again. ")
		if _, ok := a.readLine(); !ok {
			return "", false
		}
		a.header("enter the passphrase")
		fmt.Printf("\n%sSeed phrase: %d words, checksum OK%s (hidden)\n", cGreen, nWords, cReset)
	}
}

// menu shows the results. It returns true to enter another phrase, false to power off.
func (a *app) menu(entries []entry, summary string) (again bool) {
	chain := "TRON"
	for {
		a.showChain(entries, summary, chain)
		fmt.Print("\n1=TRON  2=Solana  3=new phrase  0=power off > ")
		line, ok := a.readLine()
		if !ok {
			return false
		}
		switch strings.TrimSpace(line) {
		case "1":
			chain = "TRON"
		case "2":
			chain = "Solana"
		case "3":
			return true
		case "0":
			return false
		}
	}
}

func (a *app) showChain(entries []entry, summary, chain string) {
	a.header(chain + " addresses")
	fmt.Println(summary)
	last := -1
	for _, e := range entries {
		s := schemes[e.scheme]
		if s.chain != chain {
			continue
		}
		if e.scheme != last {
			if !s.single || !schemes[max(last, 0)].single {
				fmt.Println()
			}
			fmt.Printf("%s%s  %s%s  (%s)\n", cBold, s.chain, s.pattern, cReset, s.note)
			last = e.scheme
		}
		if s.single {
			fmt.Printf("      %s\n", group4(e.addr))
		} else {
			fmt.Printf("  %2d  %s\n", e.index, group4(e.addr))
		}
	}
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

// printable replaces everything outside printable ASCII with '?'.
func printable(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c < 0x20 || c > 0x7e {
			b[i] = '?'
		}
	}
	return string(b)
}
