package main

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	dir := flag.String("dir", ".", "the folder of package proto")
	typeScript := flag.String("ts", "", "write the TypeScript types to this folder, and nothing else")
	cases := flag.Bool("cases", false, "print the inputs for the Rust example wire_samples, and nothing else")
	flag.Parse()
	if err := run(*dir, *typeScript, *cases); err != nil {
		fmt.Fprintln(os.Stderr, "gen:", err)
		os.Exit(1)
	}
}

func run(dir, typeScript string, cases bool) error {
	s, err := readSchema(dir)
	if err != nil {
		return err
	}
	switch {
	case typeScript != "":
		return s.writeTypeScript(typeScript)
	case cases:
		out := jsontext.NewEncoder(os.Stdout)
		for _, c := range s.cases() {
			if err := json.MarshalEncode(out, []string{c.typeName, c.input}); err != nil {
				return err
			}
		}
		return nil
	default:
		generated, err := s.generatedFiles()
		if err != nil {
			return err
		}
		for name, code := range generated {
			if err := os.WriteFile(filepath.Join(dir, name), code, 0o644); err != nil {
				return err
			}
		}
		return nil
	}
}

func (s *schema) generatedFiles() (map[string][]byte, error) {
	codec, err := s.codec()
	if err != nil {
		return nil, err
	}
	table, err := s.typeTable()
	return map[string][]byte{codecFile: codec, typeTableFile: table}, err
}
