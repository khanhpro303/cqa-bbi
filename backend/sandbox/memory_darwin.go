package sandbox

import (
	"log"
	"runtime/metrics"
	"time"
)

// memoryCheck is how often the child looks at what it holds.
const memoryCheck = 5 * time.Millisecond

// limitMemory ends this process once it holds more than memoryBytes. macOS
// refuses an RLIMIT_DATA below the address space the Go runtime has already
// reserved, so a developer's Mac has the child watch itself. Nothing bounds the
// memory of the programs it starts, and the Go runtime outlives RLIMIT_CPU here:
// the timeout of Run ends those. The server runs on Linux, which has both limits.
func limitMemory() error {
	go func() {
		held := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
		for range time.Tick(memoryCheck) {
			metrics.Read(held)
			if held[0].Value.Uint64()-held[1].Value.Uint64() > memoryBytes {
				log.Fatal("sandbox: out of memory")
			}
		}
	}()
	return nil
}
