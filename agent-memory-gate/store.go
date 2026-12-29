package memgate

import (
	"errors"
	"sync"
)

// Rank 表示写入来源的权威度，数值大的不能被数值小的覆盖。
var Rank = map[string]int{"digest": 1, "agent": 2, "user": 3}

type Fact struct {
	Namespace, Subject string
	Value, Version     int
	Role, Key          string
	ExpiresAt          int64 // 0 表示不过期
}

func (f Fact) expired(now int64) bool { return f.ExpiresAt != 0 && now >= f.ExpiresAt }

var (
	ErrConflict  = errors.New("version conflict")
	ErrAuthority = errors.New("lower authority cannot override")
)

type slot struct{ ns, subject string }

// Store 是单进程的 L2 事实存储。多副本部署时，幂等键和版本检查要落到数据库约束上。
type Store struct {
	mu    sync.Mutex
	facts map[slot]Fact
	seen  map[string]Fact // 幂等键 -> 首次提交的结果
	g     Guards
}

func NewStore(g Guards) *Store {
	return &Store{facts: map[slot]Fact{}, seen: map[string]Fact{}, g: g}
}

// Put 在一个临界区内完成去重、版本检查、权威度检查和写入。
// replayed 为 true 表示该幂等键已经提交过，返回首次的结果。
func (s *Store) Put(f Fact, base int, now int64) (saved, prev Fact, replayed bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if first, ok := s.seen[f.Key]; ok && s.g.Idempotency {
		return first, first, true, nil
	}
	k := slot{f.Namespace, f.Subject}
	prev = s.facts[k]
	if s.g.Version && base != prev.Version {
		return Fact{}, prev, false, ErrConflict
	}
	if s.g.Authority && !prev.expired(now) && Rank[f.Role] < Rank[prev.Role] {
		return Fact{}, prev, false, ErrAuthority
	}
	f.Version = prev.Version + 1
	s.facts[k], s.seen[f.Key] = f, f
	return f, prev, false, nil
}

func (s *Store) Get(ns, subject string, now int64) (Fact, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.facts[slot{ns, subject}]
	if !ok || (s.g.TTL && f.expired(now)) {
		return Fact{}, false
	}
	return f, true
}
