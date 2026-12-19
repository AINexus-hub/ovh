package db

import (
	"fmt"
	"testing"

	"github.com/ovh-buy/server/internal/types"
)

func BenchmarkHistoryPersistence(b *testing.B) {
	for _, size := range []int{100, 1000, 5000} {
		for _, single := range []bool{true, false} {
			mode := "snapshot"
			if single {
				mode = "single"
			}
			b.Run(fmt.Sprintf("%s/%d", mode, size), func(b *testing.B) {
				d, err := Open(b.TempDir())
				if err != nil {
					b.Fatal(err)
				}
				defer d.Close()
				rows := make([]types.PurchaseHistoryEntry, size)
				for i := range rows {
					rows[i] = types.PurchaseHistoryEntry{ID: fmt.Sprint(i), Status: "running"}
				}
				if err := d.ReplaceHistory(rows); err != nil {
					b.Fatal(err)
				}
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					rows[0].AttemptCount = i
					if single {
						err = d.UpsertHistory(rows[0])
					} else {
						err = d.ReplaceHistory(rows)
					}
					if err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
