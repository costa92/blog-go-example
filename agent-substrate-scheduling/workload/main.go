// workload 是一个假装成 Agent 的有状态 HTTP 服务：计数器只放在进程内存里，
// 另外可以占住一段随机内存，用来观察挂起和恢复的耗时怎样随状态大小变化。
package main

import (
	"crypto/rand"
	"fmt"
	"hash/crc32"
	"log"
	"net/http"
	"strconv"
	"sync"
	"time"
)

type state struct {
	mu      sync.Mutex
	count   int
	ballast []byte
}

func newHandler() http.Handler {
	s := &state{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintln(w, "ok")
	})
	// 每次请求加一。计数从不落盘，恢复后还能接着数，说明进程内存确实回来了。
	mux.HandleFunc("POST /step", func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.count++
		fmt.Fprint(w, s.count)
	})
	// 写入随机数据，避免全零页或压缩让快照显得很小。
	mux.HandleFunc("POST /alloc", func(w http.ResponseWriter, r *http.Request) {
		mb, err := strconv.Atoi(r.URL.Query().Get("mb"))
		if err != nil || mb < 0 || mb > 1024 {
			http.Error(w, "mb 必须是 0 到 1024 的整数", http.StatusBadRequest)
			return
		}
		b := make([]byte, mb<<20)
		if _, err := rand.Read(b); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.ballast = b
		fmt.Fprintf(w, "%08x", crc32.ChecksumIEEE(b))
	})
	// 读完整段内存再返回校验和：按需换页的恢复会在这里付出代价。
	mux.HandleFunc("GET /sum", func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		start := time.Now()
		sum := crc32.ChecksumIEEE(s.ballast)
		w.Header().Set("X-Sum-Ms", strconv.FormatFloat(float64(time.Since(start).Microseconds())/1000, 'f', 2, 64))
		fmt.Fprintf(w, "%08x", sum)
	})
	return mux
}

func main() {
	log.Fatal(http.ListenAndServe(":80", newHandler()))
}
