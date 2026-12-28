package importer

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"calin/internal/core"
	"calin/internal/core/store"
)

func BenchmarkImport(b *testing.B) {
	src, _ := homes(b)
	template := rustSession(b)
	var ids core.IDs
	payload := `"type":"user_message","text":"` + strings.Repeat("x", 8192) + `"`
	var size int64
	for i := range 220 {
		key := ids.Next()
		write(b, src.MetaPath(key), meta(template, key))
		f, err := os.Create(src.LogPath(key))
		check(b, err)
		lines := 1
		if i == 0 {
			lines = 4096
		}
		for n := 1; n <= lines; n++ {
			written, err := fmt.Fprint(f, event(key, n, payload))
			check(b, err)
			size += int64(written)
		}
		check(b, f.Close())
	}
	b.SetBytes(size)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dst := core.NewHome(fmt.Sprintf("%s-%d", src.Root(), i))
		report := run(b, src, dst)
		b.StopTimer()
		if report.Copied != 220 {
			b.Fatal(report)
		}
		s, err := store.Open(dst)
		check(b, err)
		all, err := s.Sessions(b.Context())
		check(b, err)
		var count uint64
		for _, session := range all {
			count += session.HeadSeq
		}
		if len(all) != 220 || count != 4096+219 {
			b.Fatal("incomplete index")
		}
		check(b, s.Close())
		b.StartTimer()
	}
}
