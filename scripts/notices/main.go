// Erzeugt internal/web/static/lizenzen.txt: alle Fremdbestandteile, die im
// fertigen Programm stecken, mit Version, Quelle und vollständigem Lizenztext.
//
//	go run ./scripts/notices
//
// Die CI prüft, dass die Datei zum aktuellen go.mod passt.
package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const out = "internal/web/static/lizenzen.txt"

type module struct{ path, version, dir string }

var licenseFile = regexp.MustCompile(`(?i)^(licen[cs]e|copying|notice|patents)([-._].*)?$`)

func main() {
	mods := map[string]module{}
	for _, goos := range []string{"linux", "windows", "darwin"} {
		cmd := exec.Command("go", "list", "-deps", "-f", "{{if .Module}}{{.Module.Path}}\t{{.Module.Version}}\t{{.Module.Dir}}{{end}}",
			"./cmd/hotelmail", "./cmd/hotelmail-demo")
		cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH=amd64", "CGO_ENABLED=0")
		cmd.Stderr = os.Stderr
		b, err := cmd.Output()
		check(err)
		for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			f := strings.Split(line, "\t")
			if len(f) == 3 && f[0] != "hotelmail" {
				mods[f[0]] = module{f[0], f[1], f[2]}
			}
		}
	}
	names := make([]string, 0, len(mods))
	for n := range mods {
		names = append(names, n)
	}
	sort.Strings(names)

	var w bytes.Buffer
	fmt.Fprintln(&w, "HotelMail – enthaltene Fremdsoftware und Lizenzen")
	fmt.Fprintln(&w, "==================================================")
	fmt.Fprintln(&w)
	fmt.Fprintln(&w, "HotelMail – Copyright (C) 2026 Dennis Westermann, entwickelt mit Claude (Anthropic) –")
	fmt.Fprintln(&w, "steht unter der GNU General Public License v3.0 (Dateien LICENSE und COPYRIGHT).")
	fmt.Fprintln(&w, "Es enthält die folgenden Bestandteile anderer Urheber. Alle Lizenzen sind mit")
	fmt.Fprintln(&w, "der GPL-3.0 vereinbar. Diese Datei wird mit `go run ./scripts/notices` erzeugt.")
	fmt.Fprintln(&w)
	fmt.Fprintln(&w, "Übersicht")
	fmt.Fprintln(&w, "---------")
	fmt.Fprintln(&w, "  Go-Standardbibliothek (golang.org)                     BSD-3-Clause")
	for _, n := range names {
		fmt.Fprintf(&w, "  %-54s %s\n", n+" "+mods[n].version, kind(mods[n].dir))
	}
	fmt.Fprintln(&w, "  Squire 2.4.11 (Editor im Browser)                      MIT")
	fmt.Fprintln(&w, "  DOMPurify 3.5.0 (HTML-Bereinigung im Browser)          Apache-2.0 (wahlweise MPL-2.0)")
	fmt.Fprintln(&w, "  Feather Icons (Formen einiger Symbole)                 MIT")
	fmt.Fprintln(&w, "  Lucide (Formen einiger Symbole im Editor)              ISC")
	fmt.Fprintln(&w)

	goroot := strings.TrimSpace(run("go", "env", "GOROOT"))
	section(&w, "Go-Standardbibliothek – https://go.dev", goroot, []string{"LICENSE", "PATENTS"})
	for _, n := range names {
		m := mods[n]
		section(&w, n+" "+m.version+" – https://"+n, m.dir, licenseFiles(m.dir))
	}
	section(&w, "Squire – https://github.com/neilj/Squire", "internal/web/static/vendor", []string{"squire.LICENSE.txt"})
	section(&w, "DOMPurify – https://github.com/cure53/DOMPurify", "internal/web/static/vendor", []string{"purify.LICENSE.txt"})
	header(&w, "Feather Icons – https://github.com/feathericons/feather")
	fmt.Fprintln(&w, "Die Strich-Symbole der Oberfläche (Büroklammer, Fahne, Papierkorb …) folgen den Formen von Feather.")
	fmt.Fprintln(&w)
	fmt.Fprint(&w, mitText("Copyright (c) 2013-2023 Cole Bemis"))
	header(&w, "Lucide – https://github.com/lucide-icons/lucide")
	fmt.Fprintln(&w, "Einige Symbole der Editor-Werkzeugleiste (Textmarker, Link …) folgen den Formen von Lucide.")
	fmt.Fprintln(&w)
	fmt.Fprint(&w, `ISC License

Copyright (c) for portions of Lucide are held by Cole Bemis 2013-2022 as part of Feather (MIT).
All other copyright (c) for Lucide are held by Lucide Contributors 2022.

Permission to use, copy, modify, and/or distribute this software for any purpose with or without
fee is hereby granted, provided that the above copyright notice and this permission notice appear
in all copies.

THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES WITH REGARD TO THIS
SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE
AUTHOR BE LIABLE FOR ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
WHATSOEVER RESULTING FROM LOSS OF USE, DATA OR PROFITS, WHETHER IN AN ACTION OF CONTRACT,
NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING OUT OF OR IN CONNECTION WITH THE USE OR PERFORMANCE
OF THIS SOFTWARE.
`)
	check(os.WriteFile(out, w.Bytes(), 0o644))
	fmt.Println("geschrieben:", out, len(names), "Go-Module")
}

func licenseFiles(dir string) []string {
	ents, err := os.ReadDir(dir)
	check(err)
	var fs []string
	for _, e := range ents {
		n := e.Name()
		if !e.IsDir() && (licenseFile.MatchString(n) || (strings.EqualFold(n, "AUTHORS") && strings.Contains(dir, "modernc.org"))) {
			fs = append(fs, n)
		}
	}
	if len(fs) == 0 {
		fmt.Fprintln(os.Stderr, "KEINE LIZENZDATEI:", dir)
		os.Exit(1)
	}
	return fs
}

func kind(dir string) string {
	var all string
	for _, f := range licenseFiles(dir) {
		if b, err := os.ReadFile(filepath.Join(dir, f)); err == nil && licenseFile.MatchString(f) && !strings.HasPrefix(strings.ToUpper(f), "PATENTS") && !strings.HasPrefix(strings.ToUpper(f), "NOTICE") {
			all += string(b)
			break
		}
	}
	switch {
	case strings.Contains(all, "Apache License"):
		return "Apache-2.0"
	case strings.Contains(all, "Permission is hereby granted"):
		return "MIT"
	case strings.Contains(all, "Neither the name"):
		return "BSD-3-Clause"
	case strings.Contains(all, "Redistribution and use"):
		return "BSD-2-Clause"
	}
	return "siehe Lizenztext"
}

func header(w *bytes.Buffer, title string) {
	fmt.Fprintln(w)
	fmt.Fprintln(w, strings.Repeat("=", 100))
	fmt.Fprintln(w, title)
	fmt.Fprintln(w, strings.Repeat("=", 100))
	fmt.Fprintln(w)
}

func section(w *bytes.Buffer, title, dir string, files []string) {
	header(w, title)
	for i, f := range files {
		b, err := os.ReadFile(filepath.Join(dir, f))
		check(err)
		if len(files) > 1 {
			if i > 0 {
				fmt.Fprintln(w)
			}
			fmt.Fprintf(w, "--- %s ---\n\n", f)
		}
		w.Write(bytes.TrimRight(bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")), "\n "))
		fmt.Fprintln(w)
	}
}

func mitText(copyright string) string {
	return "The MIT License (MIT)\n\n" + copyright + `

Permission is hereby granted, free of charge, to any person obtaining a copy of this software and
associated documentation files (the "Software"), to deal in the Software without restriction,
including without limitation the rights to use, copy, modify, merge, publish, distribute,
sublicense, and/or sell copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or
substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT
NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND
NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES
OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN
CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
`
}

func run(name string, args ...string) string {
	b, err := exec.Command(name, args...).Output()
	check(err)
	return string(b)
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
