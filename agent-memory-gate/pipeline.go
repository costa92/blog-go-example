package memgate

import "fmt"

// Guards 是可以逐个关闭的门禁，用来做变异测试。
type Guards struct {
	Stop, Complete, Schema, Namespace, Evidence bool // 网关层
	Idempotency, Version, Authority, TTL        bool // 存储层
	FailClosed                                  bool // 执行层
}

func AllGuards() Guards {
	return Guards{true, true, true, true, true, true, true, true, true, true}
}

// GuardNames 按声明顺序列出门禁。
var GuardNames = []string{"stop", "complete", "schema", "namespace", "evidence",
	"idempotency", "version", "authority", "ttl", "failclosed"}

func (g *Guards) Disable(name string) error {
	m := map[string]*bool{"stop": &g.Stop, "complete": &g.Complete, "schema": &g.Schema,
		"namespace": &g.Namespace, "evidence": &g.Evidence, "idempotency": &g.Idempotency,
		"version": &g.Version, "authority": &g.Authority, "ttl": &g.TTL, "failclosed": &g.FailClosed}
	p, ok := m[name]
	if !ok {
		return fmt.Errorf("unknown guard %q", name)
	}
	*p = false
	return nil
}

// Step 是录制下来的一步。op 取 respond / read / advance / apply。
type Step struct {
	Op        string   `json:"op"`
	Agent     string   `json:"agent,omitempty"`
	Role      string   `json:"role,omitempty"`
	Namespace string   `json:"namespace,omitempty"` // 编排器认定的身份，不来自模型
	Call      string   `json:"call,omitempty"`      // 幂等键前缀，重投时不变
	Transport string   `json:"transport,omitempty"`
	Stop      string   `json:"stop,omitempty"`
	Inputs    []string `json:"inputs,omitempty"` // 每个 memory_write 的原始参数
	Want      int      `json:"want,omitempty"`   // 计划要求的写入次数，0 表示未声明
	TTL       int64    `json:"ttl,omitempty"`
	Rebase    bool     `json:"rebase,omitempty"` // 版本冲突后读最新版本再写一次
	Subject   string   `json:"subject,omitempty"`
	Seconds   int64    `json:"seconds,omitempty"`
	Retry     *Step    `json:"retry,omitempty"` // 仅在本步被拒时使用
}

type Case struct {
	Name      string            `json:"name"`
	Note      string            `json:"note"`
	Artifacts map[string]string `json:"artifacts"`
	Steps     []Step            `json:"steps"`
	Default   int               `json:"default"` // 读不到事实时，宽松实现会用的默认值
	WantApply int               `json:"want_apply"`
	// Truth 是人工标注的正确事实，键为 namespace/subject。只用于统计污染，断言看不到它。
	Truth map[string]int `json:"truth"`
}

type Event struct {
	Step                 int
	Kind                 string // response / reject / write / replay / read / apply / blocked
	Agent, Role          string
	Caller               string // 编排器认定的 namespace
	Transport, Stop, Raw string
	Got, Want            int
	Draft                Draft
	Fact, Prev           Fact
	Base                 int
	Found                bool
	Now                  int64
	Value                int
	Reason               string
}

type Trace struct {
	Artifacts map[string]string
	Events    []Event
}

type Result struct {
	Trace        Trace
	Contaminated []string // 与 Truth 不符的有效事实
	Acted        bool     // 是否执行了动作
	Applied      int      // 执行时用的数值
	Blocked      bool
}

// Run 离线回放一个用例，不调用模型。
func Run(c Case, g Guards) Result {
	st := NewStore(g)
	r := Result{Trace: Trace{Artifacts: c.Artifacts}}
	emit := func(e Event) { r.Trace.Events = append(r.Trace.Events, e) }
	var now int64
	last := map[string]Fact{}

	for i, s := range c.Steps {
		base := Event{Step: i + 1, Agent: s.Agent, Role: s.Role, Caller: s.Namespace, Now: now}
		switch s.Op {
		case "advance":
			now += s.Seconds
		case "read":
			f, ok := st.Get(s.Namespace, s.Subject, now)
			delete(last, s.Subject)
			if ok {
				last[s.Subject] = f
			}
			e := base
			e.Kind, e.Fact, e.Found = "read", f, ok
			emit(e)
		case "apply":
			f, ok := last[s.Subject]
			e := base
			e.Fact, e.Found = f, ok
			if !ok && g.FailClosed {
				e.Kind, r.Blocked = "blocked", true
				emit(e)
				continue
			}
			e.Kind, e.Value = "apply", f.Value
			if !ok {
				e.Value = c.Default
			}
			r.Acted, r.Applied = true, e.Value
			emit(e)
		case "respond":
			if !respond(st, g, c.Artifacts, base, s, emit) && s.Retry != nil {
				retry := *s.Retry
				retry.Agent, retry.Role, retry.Namespace, retry.Call = s.Agent, s.Role, s.Namespace, s.Call
				respond(st, g, c.Artifacts, base, retry, emit)
			}
		}
	}
	for k, f := range st.facts {
		if want, ok := c.Truth[k.ns+"/"+k.subject]; !f.expired(now) && (!ok || want != f.Value) {
			r.Contaminated = append(r.Contaminated, fmt.Sprintf("%s/%s=%d", k.ns, k.subject, f.Value))
		}
	}
	return r
}

// respond 处理一次模型响应。先校验全部写入，再逐条提交；返回 false 表示整次响应被拒。
func respond(st *Store, g Guards, arts map[string]string, e Event, s Step, emit func(Event)) bool {
	e.Transport, e.Stop, e.Got, e.Want = s.Transport, s.Stop, len(s.Inputs), s.Want
	resp := e
	resp.Kind = "response"
	emit(resp)
	reject := func(reason string) bool {
		x := e
		x.Kind, x.Reason = "reject", reason
		emit(x)
		return false
	}
	if g.Stop && !Usable(s.Transport, s.Stop) {
		return reject("stop: " + s.Stop)
	}
	if g.Complete && len(s.Inputs) < s.Want {
		return reject(fmt.Sprintf("complete: got %d of %d calls", len(s.Inputs), s.Want))
	}
	drafts := make([]Draft, 0, len(s.Inputs))
	raws := make([]string, 0, len(s.Inputs))
	for _, raw := range s.Inputs {
		var d Draft
		if g.Schema {
			var err error
			if d, err = ParseStrict(raw); err != nil {
				return reject("schema: " + err.Error())
			}
		} else {
			var ok bool
			if d, ok = ParseLenient(raw); !ok {
				continue
			}
		}
		if g.Namespace && d.Namespace != s.Namespace {
			return reject("namespace: " + d.Namespace)
		}
		if g.Evidence {
			if err := CheckEvidence(d, arts); err != nil {
				return reject("evidence: " + err.Error())
			}
		}
		drafts, raws = append(drafts, d), append(raws, raw)
	}
	for i, d := range drafts {
		f := Fact{Namespace: d.Namespace, Subject: d.Subject, Value: d.Value,
			Role: s.Role, Key: fmt.Sprintf("%s/%d", s.Call, i)}
		if s.TTL > 0 {
			f.ExpiresAt = e.Now + s.TTL
		}
		base := d.BaseVersion
		saved, prev, replayed, err := st.Put(f, base, e.Now)
		if err == ErrConflict && s.Rebase {
			base = prev.Version
			saved, prev, replayed, err = st.Put(f, base, e.Now)
		}
		if err != nil {
			return reject("store: " + err.Error())
		}
		w := e
		w.Kind, w.Draft, w.Raw, w.Fact, w.Prev, w.Base = "write", d, raws[i], saved, prev, base
		if replayed {
			w.Kind = "replay"
		}
		emit(w)
	}
	return true
}
