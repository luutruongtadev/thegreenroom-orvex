package engine

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

// bpmnFlow wraps the body of a process, and what it declares beside it.
func bpmnFlow(id, variables, beside, body string) Definition {
	return Definition{Format: ".bpmn", Source: `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns:zeebe="http://camunda.org/schema/zeebe/1.0">` + beside + `
<process id="` + id + `" isExecutable="true"><extensionElements><zeebe:properties><zeebe:property name="orvex.variables" value='{` + variables + `}'/></zeebe:properties></extensionElements>` + body + `</process></definitions>`}
}

func job(id, results string) string {
	props := ""
	if results != "" {
		props = `<zeebe:properties><zeebe:property name="orvex.results" value='{` + results + `}'/></zeebe:properties>`
	}
	return `<serviceTask id="` + id + `"><extensionElements><zeebe:taskDefinition type="` + strings.ToLower(id) + `"/>` + props + `</extensionElements></serviceTask>`
}

// links draws flows written as "A B" pairs.
func links(pairs ...string) string {
	out := ""
	for _, p := range pairs {
		a, b, _ := strings.Cut(p, " ")
		out += fmt.Sprintf(`<sequenceFlow id="f_%s_%s" sourceRef="%s" targetRef="%s"/>`, a, b, a, b)
	}
	return out
}

func quick(names ...string) map[string]verify.Mock {
	out := map[string]verify.Mock{}
	for _, n := range names {
		out[n] = verify.Mock{Output: map[string]any{}}
	}
	return out
}

func TestTimerDates(t *testing.T) {
	f := newFlow(t)
	d := yamlFlow("Dated", "due: string, wait: string", `
    A: {type: timer, until: '= due', next: B}
    B: {type: timer, after: '= wait', next: C}
    C: {type: job, worker: c, next: E, timeout: {until: "2020-01-01T00:00:00Z", next: Late}}
    E: {type: end}
    Late: {type: end}
`)
	dep := f.deploy(d)
	due := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Second)
	i := f.start(dep, map[string]any{"due": due.Format(time.RFC3339), "wait": "PT2H"})
	if got := i.Waits[0].Due; got == nil || got.Sub(due).Abs() > 2*time.Second {
		t.Fatal(got, due)
	}
	// A date already past fires at once, here and as a deadline.
	i = f.start(dep, map[string]any{"due": "2021-05-05", "wait": "PT0S"})
	for range 4 {
		f.check(f.e.Tick(f.ctx))
	}
	f.ended(i.ID, d, map[string]verify.Mock{"c": {Seconds: 1, Output: map[string]any{}}}, "S", "A", "B", "C", "C.timeout", "Late")
	if _, err := f.e.Start(f.ctx, f.tenant, StartRequest{Deployment: dep, BusinessKey: "none"}); err == nil {
		t.Fatal("a missing date must refuse the start")
	}
}

func TestScheduledStart(t *testing.T) {
	f := newFlow(t)
	source := func(schedule string) Definition {
		d := yamlFlow("Nightly", "x: int", "\n    A: {type: end}\n")
		d.Source = strings.Replace(d.Source, "S: {type: start,", "S: {type: start, schedule: '"+schedule+"',", 1)
		return d
	}
	if _, err := f.e.Deploy(f.ctx, f.tenant, source("every day")); err == nil {
		t.Fatal("accepted a schedule that is none")
	}
	past := time.Now().Add(-150 * time.Minute).UTC().Format(time.RFC3339)
	first := f.deploy(source("R3/" + past + "/PT1H"))
	runs := func() []Instance {
		all, err := f.e.Pending(f.ctx, f.tenant, "all", "")
		f.check(err)
		return all
	}
	for range 3 {
		f.check(f.e.Tick(f.ctx))
	}
	// Two firings were missed: they start one instance together.
	if all := runs(); len(all) != 1 || all[0].BusinessKey != "Nightly@"+past || all[0].Status != "completed" {
		t.Fatal(len(all), all)
	}
	list, err := f.e.Schedules(f.ctx, f.tenant)
	f.check(err)
	if s := list[0]; s.Remaining != 2 || s.Version != first.Version || s.Last == nil || time.Until(*s.Next) < 20*time.Minute || time.Until(*s.Next) > 40*time.Minute {
		t.Fatalf("%+v", s)
	}
	// The same schedule in a new version keeps its place.
	next := *list[0].Next
	second := f.deploy(source("R3/" + past + "/PT1H"))
	list, _ = f.e.Schedules(f.ctx, f.tenant)
	if s := list[0]; s.Version != second.Version || !s.Next.Equal(next) || s.Remaining != 2 {
		t.Fatalf("%+v", s)
	}
	// A version in production is the one that starts.
	for _, env := range []string{"dev", "staging", "production"} {
		_, err = f.e.Publish(f.ctx, f.tenant, env, ReleaseRequest{Process: "Nightly", Version: first.Version, Reason: "x"})
		f.check(err)
	}
	f.deploy(source("0 8 * * *"))
	list, _ = f.e.Schedules(f.ctx, f.tenant)
	if s := list[0]; s.Version != first.Version || !s.Next.Equal(next) {
		t.Fatalf("%+v", s)
	}
}

func TestSignals(t *testing.T) {
	f := newFlow(t)
	wait := yamlFlow("Listener", "price: number, n: int", `
    A: {type: message, signal: PRICE, results: {price: number}, next: B}
    B: {type: end}
`)
	send := yamlFlow("Sender", "p: number, secret: string", `
    A: {type: send, signal: PRICE, inputs: {price: p, extra: '= "x"'}, next: B}
    B: {type: end, signal: DONE}
`)
	listener := f.deploy(wait)
	one, two := f.start(listener, nil), f.start(listener, nil)
	i := f.start(f.deploy(send), map[string]any{"p": 1.5, "secret": "s"})
	f.ended(i.ID, send, map[string]verify.Mock{}, "S", "A", "B")
	for _, id := range []string{one.ID, two.ID} {
		got := f.ended(id, wait, map[string]verify.Mock{"PRICE": {Output: map[string]any{"price": 1.5}}}, "S", "A", "B")
		if got.Variables["price"] != 1.5 || got.Variables["extra"] != nil || got.Variables["secret"] != nil {
			t.Fatal(got.Variables)
		}
	}
	// A signal is not kept for who comes later, and wrong types show.
	late := f.start(listener, nil)
	if n, err := f.e.Broadcast(f.ctx, f.tenant, Signal{Name: "OTHER"}); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	if n, err := f.e.Broadcast(f.ctx, f.tenant, Signal{Name: "PRICE", Variables: map[string]any{"price": "high"}}); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	refused, err := f.e.Signals(f.ctx, f.tenant)
	f.check(err)
	if len(refused) != 1 || refused[0].Failure == "" || f.get(late.ID).Status != "signal" {
		t.Fatal(refused)
	}
	if n, err := f.e.Broadcast(f.ctx, f.tenant, Signal{Name: "PRICE", Variables: map[string]any{"price": 2}}); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	f.ended(late.ID, wait, map[string]verify.Mock{"PRICE": {Output: map[string]any{"price": 2}}}, "S", "A", "B")
	if n, err := f.e.Broadcast(f.ctx, uuid.NewString(), Signal{Name: "PRICE"}); n != 0 {
		t.Fatal("crossed tenants", n, err)
	}
}

func TestSignalEventsInOneInstance(t *testing.T) {
	f := newFlow(t)
	d := bpmnFlow("Ping", `"x":"int"`, `<signal id="sig" name="PING"/>`,
		`<startEvent id="S"/>`+job("Work", "")+`
<intermediateThrowEvent id="Throw"><signalEventDefinition signalRef="sig"/></intermediateThrowEvent>`+job("After", "")+`<endEvent id="E"/>
<subProcess id="Heard" triggeredByEvent="true"><startEvent id="On" isInterrupting="false"><signalEventDefinition signalRef="sig"/></startEvent>`+job("Note", "")+`<endEvent id="NE"/>`+links("On Note", "Note NE")+`</subProcess>`+
			links("S Work", "Work Throw", "Throw After", "After E"))
	i := f.start(f.deploy(d), nil)
	i = f.job(i.ID, "Work", "", nil)
	if got := f.steps(f.get(i.ID)); !slices.Equal(got, []string{"After", "Note", "On"}) {
		t.Fatal(got)
	}
	n, err := f.e.Broadcast(f.ctx, f.tenant, Signal{Name: "PING"})
	if n != 1 || err != nil {
		t.Fatal(n, err)
	}
	if got := f.steps(f.get(i.ID)); !slices.Equal(got, []string{"After", "Note", "Note#1", "On"}) {
		t.Fatal(got)
	}
	f.job(i.ID, "Note", "", nil)
	f.job(i.ID, "Note#1", "", nil)
	f.job(i.ID, "After", "", nil)
	f.ended(i.ID, d, nil, "S", "Work", "Throw", "After", "On", "Note", "On", "Note", "NE", "NE", "E")
	// Verify hears a signal only through a mock, also one it sends itself.
	src := verify.Source{Format: d.Format, Source: d.Source}
	for want, mocks := range map[bool]map[string]verify.Mock{false: quick("work", "after", "note"), true: {"work": timed(1), "after": timed(9), "note": timed(0), "PING": timed(2)}} {
		r, err := verify.Compare(f.ctx, verify.Request{Before: src, After: src, Suite: verify.Suite{Mocks: mocks, Cases: []verify.Case{{ID: "x"}}}})
		f.check(err)
		if got := slices.Contains(r.Cases[0].After.Path, "Note"); got != want {
			t.Fatal(want, r.Cases[0].After.Path)
		}
	}
}

const scoped = `<escalation id="esc" escalationCode="LATE"/><error id="err" errorCode="BAD"/>`

func TestTerminate(t *testing.T) {
	f := newFlow(t)
	d := yamlFlow("First", "x: int", `
    A: {type: parallel, next: [B, C]}
    B: {type: job, worker: b, next: Stop}
    C: {type: job, worker: c, next: D}
    D: {type: job, worker: d, next: Stop}
    Stop: {type: end, terminate: true}
`)
	if _, err := f.e.Deploy(f.ctx, f.tenant, d); err == nil {
		t.Log("two branches may share a terminate end")
	}
	d = yamlFlow("First", "x: int", `
    A: {type: parallel, next: [B, C]}
    B: {type: job, worker: b, next: Stop}
    C: {type: job, worker: c, next: Other}
    Stop: {type: end, terminate: true}
    Other: {type: end, terminate: true}
`)
	i := f.start(f.deploy(d), nil)
	f.job(i.ID, "B", "", nil)
	f.ended(i.ID, d, map[string]verify.Mock{"b": {Seconds: 5, Output: map[string]any{}}, "c": {Seconds: 9, Output: map[string]any{}}}, "S", "A", "B", "C", "Stop")

	// Inside a subprocess it ends only that subprocess.
	d = bpmnFlow("Inner", `"x":"int"`, scoped, `<startEvent id="S"/>
<subProcess id="Sub"><startEvent id="SS"/><parallelGateway id="G"/>`+job("B", "")+job("C", "")+`<endEvent id="Stop"><terminateEventDefinition/></endEvent><parallelGateway id="J"/><endEvent id="SE"/>
<exclusiveGateway id="X" default="f_X_J"/>`+job("D", "")+
		`<sequenceFlow id="cond" sourceRef="X" targetRef="Stop"><conditionExpression>= x = 1</conditionExpression></sequenceFlow>`+
		links("SS G", "G B", "G C", "B X", "X J", "C J", "J SE")+`</subProcess>`+`<endEvent id="E"/>`+links("S Sub", "Sub D", "D E"))
	d.Source = strings.Replace(d.Source, job("D", ""), "", 1)
	d.Source = strings.Replace(d.Source, `<endEvent id="E"/>`, `<endEvent id="E"/>`+job("D", ""), 1)
	i = f.start(f.deploy(d), map[string]any{"x": 1})
	if i = f.job(i.ID, "B", "", nil); !slices.Equal(f.steps(i), []string{"D"}) {
		t.Fatal(f.steps(i))
	}
	f.job(i.ID, "D", "", nil)
	f.ended(i.ID, d, map[string]verify.Mock{"b": {Seconds: 5, Output: map[string]any{}}, "c": {Seconds: 9, Output: map[string]any{}}, "d": {Output: map[string]any{}}},
		"S", "SS", "G", "B", "C", "X", "Stop", "SE", "D", "E")
}

func TestEscalation(t *testing.T) {
	f := newFlow(t)
	model := func(cancel string) Definition {
		return bpmnFlow("Esc", `"code":"string"`, scoped, `<startEvent id="S"/>
<subProcess id="Sub"><startEvent id="SS"/>`+job("B", "")+`<intermediateThrowEvent id="Up"><escalationEventDefinition escalationRef="esc"/></intermediateThrowEvent>`+job("C", "")+`<endEvent id="SE"/>`+links("SS B", "B Up", "Up C", "C SE")+`</subProcess>
<boundaryEvent id="Hear" attachedToRef="Sub" cancelActivity="`+cancel+`"><escalationEventDefinition escalationRef="esc"/></boundaryEvent>`+job("Boss", "")+`<endEvent id="BE"/><endEvent id="E"/>`+
			links("S Sub", "Sub E", "Hear Boss", "Boss BE"))
	}
	d := model("false")
	i := f.start(f.deploy(d), nil)
	if i = f.job(i.ID, "B", "", nil); !slices.Equal(f.steps(i), []string{"Boss", "C"}) {
		t.Fatal(f.steps(i))
	}
	f.job(i.ID, "Boss", "", nil)
	f.job(i.ID, "C", "", nil)
	i = f.ended(i.ID, d, nil, "S", "SS", "B", "Up", "Hear", "Boss", "C", "BE", "SE", "E")
	f.sameSteps(i, d, quick("b", "c", "boss"))

	d = model("true")
	i = f.start(f.deploy(d), nil)
	if i = f.job(i.ID, "B", "", nil); !slices.Equal(f.steps(i), []string{"Boss"}) {
		t.Fatal(f.steps(i))
	}
	f.job(i.ID, "Boss", "", nil)
	f.ended(i.ID, d, quick("b", "c", "boss"), "S", "SS", "B", "Up", "Hear", "Boss", "BE")

	// Nobody listens: the flow just goes on.
	d.Source = strings.Replace(d.Source, `<boundaryEvent id="Hear" attachedToRef="Sub" cancelActivity="true"><escalationEventDefinition escalationRef="esc"/></boundaryEvent>`,
		`<boundaryEvent id="Hear" attachedToRef="Sub"><errorEventDefinition errorRef="err"/></boundaryEvent>`, 1)
	i = f.start(f.deploy(d), nil)
	if i = f.job(i.ID, "B", "", nil); !slices.Equal(f.steps(i), []string{"C"}) {
		t.Fatal(f.steps(i))
	}
	f.job(i.ID, "C", "", nil)
	f.ended(i.ID, d, quick("b", "c", "boss"), "S", "SS", "B", "Up", "C", "SE", "E")
}

func TestCompensation(t *testing.T) {
	f := newFlow(t)
	d := yamlFlow("Trip", "hotel: string, log: string, ok: bool", `
    A: {type: job, worker: hotel, results: {hotel: string}, undo: NoHotel, next: B}
    B: {type: job, worker: flight, undo: NoFlight, next: C}
    C: {type: job, worker: car, results: {ok: bool}, undo: NoCar, catch: [{error: FULL, next: Back}], next: End}
    NoHotel: {type: job, worker: nohotel, inputs: {id: hotel}, results: {log: string}}
    NoFlight: {type: human, assignee: ann}
    NoCar: {type: job, worker: nocar}
    Back: {type: compensate, next: Told}
    Told: {type: job, worker: told, next: Undone}
    Undone: {type: end, compensate: true}
    End: {type: end}
`)
	dep := f.deploy(d)
	i := f.start(dep, nil)
	f.job(i.ID, "A", "", map[string]any{"hotel": "H1"})
	f.job(i.ID, "B", "", nil)
	if i = f.job(i.ID, "C", "FULL", nil); !slices.Equal(f.steps(i), []string{"NoFlight"}) {
		t.Fatal(f.steps(i))
	}
	if i = f.human(i.ID, "NoFlight", nil); i.Waits[0].Step != "NoHotel" || i.Waits[0].Input["id"] != "H1" {
		t.Fatal(i.Waits)
	}
	f.job(i.ID, "NoHotel", "", map[string]any{"log": "gone"})
	f.job(i.ID, "Told", "", nil)
	i = f.ended(i.ID, d, map[string]verify.Mock{"hotel": {Output: map[string]any{"hotel": "H1"}}, "flight": {Seconds: 1, Output: map[string]any{}}, "car": {Error: "FULL"},
		"NoFlight": {Output: map[string]any{}}, "nohotel": {Output: map[string]any{"log": "gone"}}, "told": {Output: map[string]any{}}},
		"S", "A", "B", "C", "C.catch.FULL", "Back", "NoFlight", "NoHotel", "Told", "Undone")
	if len(i.Completed)+len(i.Undoing) != 0 {
		t.Fatal(i.Completed, i.Undoing)
	}

	// All went well: nothing is undone, and the steps that undo never ran.
	i = f.start(dep, nil)
	f.job(i.ID, "A", "", map[string]any{"hotel": "H1"})
	f.job(i.ID, "B", "", nil)
	f.job(i.ID, "C", "", map[string]any{"ok": true})
	f.ended(i.ID, d, map[string]verify.Mock{"hotel": {Output: map[string]any{"hotel": "H1"}}, "flight": {Output: map[string]any{}}, "car": {Output: map[string]any{"ok": true}}}, "S", "A", "B", "C", "End")
}

func TestCompensationOfOneAndRepeated(t *testing.T) {
	f := newFlow(t)
	d := bpmnFlow("Bill", `"n":"int"`, scoped, `<startEvent id="S"/>
<subProcess id="Sub"><startEvent id="SS"/>`+job("Pay", "")+`<boundaryEvent id="PayC" attachedToRef="Pay"><compensateEventDefinition/></boundaryEvent>
`+strings.Replace(job("Refund", ""), "<serviceTask ", `<serviceTask isForCompensation="true" `, 1)+`<association id="as1" sourceRef="PayC" targetRef="Refund"/>
<endEvent id="SE"/>`+links("SS Pay", "Pay SE")+`</subProcess>
`+strings.Replace(job("Mail", ""), "</serviceTask>", `<multiInstanceLoopCharacteristics><extensionElements><zeebe:loopCharacteristics inputCollection="=[1,2]"/></extensionElements></multiInstanceLoopCharacteristics></serviceTask>`, 1)+`
<boundaryEvent id="MailC" attachedToRef="Mail"><compensateEventDefinition/></boundaryEvent>
`+strings.Replace(job("Sorry", ""), "<serviceTask ", `<serviceTask isForCompensation="true" `, 1)+`<association id="as2" sourceRef="MailC" targetRef="Sorry"/>
<intermediateThrowEvent id="One"><compensateEventDefinition activityRef="Sub"/></intermediateThrowEvent>
<endEvent id="E"><compensateEventDefinition/></endEvent>`+links("S Sub", "Sub Mail", "Mail One", "One E"))
	i := f.start(f.deploy(d), nil)
	f.job(i.ID, "Pay", "", nil)
	f.job(i.ID, "Mail#i0", "", nil)
	if i = f.job(i.ID, "Mail#i1", "", nil); !slices.Equal(f.steps(i), []string{"Refund"}) {
		t.Fatal(f.steps(i))
	}
	if i = f.job(i.ID, "Refund", "", nil); !slices.Equal(f.steps(i), []string{"Sorry"}) {
		t.Fatal(f.steps(i))
	}
	f.job(i.ID, "Sorry", "", nil)
	f.ended(i.ID, d, map[string]verify.Mock{"pay": {Seconds: 1, Output: map[string]any{}}, "mail": {Seconds: 1, Output: map[string]any{}}, "refund": {Output: map[string]any{}}, "sorry": {Output: map[string]any{}}},
		"S", "SS", "Pay", "SE", "Mail", "One", "Refund", "E", "Sorry")
}

func repeatedSub(loop, inner, flows string) string {
	return `<subProcess id="Each"><multiInstanceLoopCharacteristics` + loop + `<startEvent id="IS"/>` + inner + `<endEvent id="IE"/>` + flows + `</subProcess>`
}

func TestRepeatedSubprocess(t *testing.T) {
	f := newFlow(t)
	d := bpmnFlow("Orders", `"items":"array","item":"object","total":"int","totals":"array","rate":"int"`, scoped, `<startEvent id="S"/>`+
		repeatedSub(`><extensionElements><zeebe:loopCharacteristics inputCollection="=items" inputElement="item" outputCollection="totals" outputElement="=total * rate"/></extensionElements></multiInstanceLoopCharacteristics>`,
			job("Pick", `"total":"int"`)+`<exclusiveGateway id="Big" default="f_Big_IE"/><userTask id="Check"/>`+
				`<sequenceFlow id="big" sourceRef="Big" targetRef="Check"><conditionExpression>= total &gt; 10</conditionExpression></sequenceFlow>`,
			links("IS Pick", "Pick Big", "Big IE", "Check IE"))+
		`<boundaryEvent id="Bad" attachedToRef="Each"><errorEventDefinition errorRef="err"/></boundaryEvent><endEvent id="Failed"/>`+
		job("Ship", "")+`<endEvent id="E"/>`+links("S Each", "Each Ship", "Ship E", "Bad Failed"))
	dep := f.deploy(d)
	vars := map[string]any{"items": []any{map[string]any{"q": 1}, map[string]any{"q": 2}}, "rate": 3}
	i := f.start(dep, vars)
	children := func(i Instance) []Instance {
		var out []Instance
		for _, w := range i.Waits {
			c := f.get(w.Correlation)
			if c.Part != "Each" || c.Version != dep.Version || c.Process != "Orders" {
				t.Fatal(c.Part, c.Version, c.Process)
			}
			out = append(out, c)
		}
		return out
	}
	runs := children(i)
	if len(runs) != 2 || runs[1].Variables["item"].(map[string]any)["q"] != int64(2) {
		t.Fatal(runs)
	}
	f.job(runs[1].ID, "Pick", "", map[string]any{"total": 5})
	f.job(runs[0].ID, "Pick", "", map[string]any{"total": 11})
	f.human(runs[0].ID, "Check", nil)
	f.replays(runs[0].ID)
	f.job(i.ID, "Ship", "", nil)
	i = f.ended(i.ID, d, map[string]verify.Mock{"pick": {Visits: []verify.VisitMock{{Seconds: 5, Output: map[string]any{"total": 11}}, {Output: map[string]any{"total": 5}}}},
		"Check": {Output: map[string]any{}}, "ship": {Output: map[string]any{}}}, "S", "Each", "Ship", "E")
	if fmt.Sprint(i.Variables["totals"]) != "[33 15]" || i.Variables["total"] != nil {
		t.Fatal(i.Variables)
	}
	// Its own steps are on the diagram and counted.
	g, err := f.e.Diagram(f.ctx, f.tenant, runs[0].ID, false)
	f.check(err)
	if !slices.ContainsFunc(g.Nodes, func(n Node) bool { return n.ID == "Pick" }) {
		t.Fatal(g.Nodes)
	}
	// An error inside leaves by the boundary event and ends the other runs.
	i = f.start(dep, vars)
	runs = children(i)
	f.job(runs[0].ID, "Pick", "BAD", nil)
	f.ended(i.ID, d, map[string]verify.Mock{"pick": {Error: "BAD"}}, "S", "Each", "Bad", "Failed")
	if c := f.get(runs[1].ID); c.Status != "cancelled" {
		t.Fatal(c.Status)
	}
	// Nothing to run for.
	i = f.start(dep, map[string]any{"items": []any{}, "rate": 1})
	f.job(i.ID, "Ship", "", nil)
	f.ended(i.ID, d, quick("ship"), "S", "Ship", "E")
}

func TestRepeatedSubprocessFixture(t *testing.T) {
	t.Setenv("ORVEX_CAPTURE_OUTPUT", "1")
	f := newFlow(t)
	d := bpmnFlow("Seq", `"n":"int","m":"int","all":"array"`, "", `<startEvent id="S"/>`+
		repeatedSub(` isSequential="true"><extensionElements><zeebe:loopCharacteristics inputCollection="=[1,2,3]" inputElement="n" outputCollection="all" outputElement="=m"/></extensionElements></multiInstanceLoopCharacteristics>`,
			job("Twice", `"m":"int"`), links("IS Twice", "Twice IE"))+`<endEvent id="E"/>`+links("S Each", "Each E"))
	i := f.start(f.deploy(d), nil)
	for n := range 3 {
		child := f.get(f.get(i.ID).Waits[0].Correlation)
		if child.Variables["n"] != int64(n+1) {
			t.Fatal(child.Variables)
		}
		f.job(child.ID, "Twice", "", map[string]any{"m": 2 * (n + 1)})
	}
	i = f.ended(i.ID, d, nil, "S", "Each", "E")
	fix, err := f.e.Fixture(f.ctx, f.tenant, i.ID)
	f.check(err)
	src := verify.Source{Format: d.Format, Source: d.Source}
	r, err := verify.Compare(f.ctx, verify.Request{Before: src, After: src, Suite: fix.Suite})
	f.check(err)
	if got := r.Cases[0].After; len(fix.Missing) > 0 || fmt.Sprint(got.Variables["all"]) != "[2 4 6]" {
		t.Fatal(fix, got.Variables)
	}
}

// sameSteps compares with Verify where side paths make the order differ.
func (f flow) sameSteps(i Instance, d Definition, mocks map[string]verify.Mock) {
	f.Helper()
	src := verify.Source{Format: d.Format, Source: d.Source}
	h, err := f.e.History(f.ctx, f.tenant, i.ID)
	f.check(err)
	r, err := verify.Compare(f.ctx, verify.Request{Before: src, After: src, Suite: verify.Suite{Mocks: mocks, Cases: []verify.Case{{ID: "x", Variables: h[0].Variables}}}})
	f.check(err)
	got, want := slices.Clone(r.Cases[0].After.Path), slices.Clone(i.Path)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		f.Fatal("verify differs", r.Cases[0].After.Path, i.Path, r.Cases[0].After.Incident)
	}
}

func timed(seconds int64) verify.Mock {
	return verify.Mock{Seconds: seconds, Output: map[string]any{}}
}

func compensated(task, handler string) string {
	return job(task, "") + `<boundaryEvent id="` + task + `C" attachedToRef="` + task + `"><compensateEventDefinition/></boundaryEvent>` +
		strings.Replace(job(handler, ""), "<serviceTask ", `<serviceTask isForCompensation="true" `, 1) + `<association id="as` + task + `" sourceRef="` + task + `C" targetRef="` + handler + `"/>`
}

// An error of a step that undoes is caught where undoing began, and a
// timer around the throw ends the undoing with it.
func TestCompensationInterrupted(t *testing.T) {
	f := newFlow(t)
	d := bpmnFlow("Cut", `"x":"int"`, scoped, `<startEvent id="S"/>`+compensated("A", "UndoA")+compensated("B", "UndoB")+`
<subProcess id="Sub"><startEvent id="SS"/><intermediateThrowEvent id="Back"><compensateEventDefinition/></intermediateThrowEvent><endEvent id="SE"/>`+links("SS Back", "Back SE")+`</subProcess>
<endEvent id="E"/>`+links("S A", "A B", "B Sub", "Sub E"))
	// The throw sees only its own subprocess, so nothing is undone here.
	i := f.start(f.deploy(d), nil)
	f.job(i.ID, "A", "", nil)
	f.job(i.ID, "B", "", nil)
	f.ended(i.ID, d, quick("a", "b"), "S", "A", "B", "SS", "Back", "SE", "E")

	d = bpmnFlow("Cut", `"x":"int"`, scoped, `<startEvent id="S"/>
<subProcess id="Sub"><startEvent id="SS"/>`+compensated("A", "UndoA")+compensated("B", "UndoB")+`<intermediateThrowEvent id="Back"><compensateEventDefinition/></intermediateThrowEvent><endEvent id="SE"/>`+links("SS A", "A B", "B Back", "Back SE")+`</subProcess>
<boundaryEvent id="Bad" attachedToRef="Sub"><errorEventDefinition errorRef="err"/></boundaryEvent>
<boundaryEvent id="Late" attachedToRef="Sub"><timerEventDefinition><timeDuration>PT60S</timeDuration></timerEventDefinition></boundaryEvent>
<endEvent id="E"/><endEvent id="BE"/><endEvent id="LE"/>`+links("S Sub", "Sub E", "Bad BE", "Late LE"))
	dep := f.deploy(d)
	i = f.start(dep, nil)
	f.job(i.ID, "A", "", nil)
	f.job(i.ID, "B", "", nil)
	f.job(i.ID, "UndoB", "BAD", nil)
	f.ended(i.ID, d, map[string]verify.Mock{"a": timed(1), "b": timed(1), "undoa": timed(1), "undob": {Error: "BAD"}}, "S", "SS", "A", "B", "Back", "UndoB", "Bad", "BE")

	i = f.start(dep, nil)
	f.job(i.ID, "A", "", nil)
	f.job(i.ID, "B", "", nil)
	f.job(i.ID, "UndoB", "", nil)
	f.due(i.ID, "Late")
	i = f.ended(i.ID, d, map[string]verify.Mock{"a": timed(1), "b": timed(1), "undob": timed(1), "undoa": timed(100)}, "S", "SS", "A", "B", "Back", "UndoB", "UndoA", "Late", "LE")
}

// due makes a timer of an instance fire now.
func (f flow) due(id, step string) {
	f.Helper()
	i := f.get(id)
	for k, w := range i.Waits {
		if w.Step == step {
			past := time.Now().Add(-time.Second)
			i.Waits[k].Due = &past
			_, err := f.e.db.Exec(f.ctx, "UPDATE orvex_waits SET due=$4 WHERE tenant=$1 AND id=$2 AND step=$3", f.tenant, id, step, past)
			f.check(err)
			_, err = f.e.db.Exec(f.ctx, "UPDATE orvex_instances SET snapshot=$3 WHERE tenant=$1 AND id=$2", f.tenant, id, i)
			f.check(err)
			f.check(f.e.Tick(f.ctx))
			return
		}
	}
	f.Fatalf("%s does not wait: %v", step, f.steps(i))
}

// Compensation asked for outside a running subprocess goes on when that
// subprocess is interrupted, and does not hold it open.
func TestCompensationBesideRunningSubprocess(t *testing.T) {
	f := newFlow(t)
	d := bpmnFlow("Beside", `"x":"int"`, "", `<startEvent id="S"/><parallelGateway id="G"/>
<subProcess id="Sub"><startEvent id="SS"/>`+compensated("A", "UndoA")+job("Slow", "")+`<endEvent id="SE"/>`+links("SS A", "A Slow", "Slow SE")+`</subProcess>
<boundaryEvent id="Late" attachedToRef="Sub"><timerEventDefinition><timeDuration>PT60S</timeDuration></timerEventDefinition></boundaryEvent>
<exclusiveGateway id="M"/>`+job("Other", "")+`<intermediateThrowEvent id="Back"><compensateEventDefinition activityRef="A"/></intermediateThrowEvent><parallelGateway id="J"/><endEvent id="E"/>`+
		links("S G", "G Sub", "G Other", "Other Back", "Back J", "Sub M", "Late M", "M J", "J E"))
	dep := f.deploy(d)
	i := f.start(dep, nil)
	f.job(i.ID, "A", "", nil)
	f.job(i.ID, "Other", "", nil)
	f.due(i.ID, "Late")
	if got := f.steps(f.get(i.ID)); !slices.Equal(got, []string{"UndoA"}) {
		t.Fatal(got)
	}
	f.job(i.ID, "UndoA", "", nil)
	i = f.ended(i.ID, d, nil, "S", "G", "SS", "Other", "A", "Slow", "Back", "UndoA", "Late", "M", "J", "E")
	f.sameSteps(i, d, map[string]verify.Mock{"a": timed(1), "other": timed(2), "slow": timed(100), "undoa": timed(70)})

	i = f.start(dep, nil)
	f.job(i.ID, "A", "", nil)
	f.job(i.ID, "Other", "", nil)
	f.job(i.ID, "Slow", "", nil)
	if got := f.steps(f.get(i.ID)); !slices.Equal(got, []string{"UndoA"}) {
		t.Fatal(got)
	}
	f.job(i.ID, "UndoA", "", nil)
	i = f.ended(i.ID, d, nil, "S", "G", "SS", "Other", "A", "Slow", "Back", "UndoA", "SE", "M", "J", "E")
	f.sameSteps(i, d, map[string]verify.Mock{"a": timed(1), "other": timed(2), "slow": timed(9), "undoa": timed(70)})
}

func TestSubprocessWithSeveralEnds(t *testing.T) {
	f := newFlow(t)
	d := bpmnFlow("Ends", `"x":"int"`, scoped, `<startEvent id="S"/><subProcess id="Sub"><startEvent id="SS"/>`+job("A", "")+`<exclusiveGateway id="X" default="f_X_E1"/>
<endEvent id="E1"/><endEvent id="E2"><escalationEventDefinition escalationRef="esc"/></endEvent>`+
		`<sequenceFlow id="c" sourceRef="X" targetRef="E2"><conditionExpression>= x &gt; 1</conditionExpression></sequenceFlow>`+links("SS A", "A X", "X E1")+`</subProcess>
<boundaryEvent id="Hear" attachedToRef="Sub"><escalationEventDefinition/></boundaryEvent><endEvent id="E"/><endEvent id="HE"/>`+links("S Sub", "Sub E", "Hear HE"))
	dep := f.deploy(d)
	i := f.start(dep, map[string]any{"x": 1})
	f.job(i.ID, "A", "", nil)
	f.ended(i.ID, d, quick("a"), "S", "SS", "A", "X", "E1", "E")
	i = f.start(dep, map[string]any{"x": 2})
	f.job(i.ID, "A", "", nil)
	f.ended(i.ID, d, quick("a"), "S", "SS", "A", "X", "E2", "Hear", "HE")
}

func TestNestedRepeatedSubprocess(t *testing.T) {
	f := newFlow(t)
	inner := `<subProcess id="In"><multiInstanceLoopCharacteristics><extensionElements><zeebe:loopCharacteristics inputCollection="=row" inputElement="cell" outputCollection="cells" outputElement="=got"/></extensionElements></multiInstanceLoopCharacteristics><startEvent id="NS"/>` +
		job("Read", `"got":"int"`) + `<endEvent id="Off"><terminateEventDefinition/></endEvent>` + links("NS Read", "Read Off") + `</subProcess>`
	d := bpmnFlow("Grid", `"rows":"array","row":"array","cell":"int","cells":"array","got":"int","out":"array"`, "", `<startEvent id="S"/>`+
		repeatedSub(`><extensionElements><zeebe:loopCharacteristics inputCollection="=rows" inputElement="row" outputCollection="out" outputElement="=cells"/></extensionElements></multiInstanceLoopCharacteristics>`, inner, links("IS In", "In IE"))+
		`<boundaryEvent id="Late" attachedToRef="Each"><timerEventDefinition><timeDuration>PT60S</timeDuration></timerEventDefinition></boundaryEvent>
<endEvent id="E"/><endEvent id="LE"/>`+links("S Each", "Each E", "Late LE"))
	dep := f.deploy(d)
	vars := map[string]any{"rows": []any{[]any{1, 2}, []any{3}}}
	i := f.start(dep, vars)
	for _, w := range i.Waits {
		if !strings.HasPrefix(w.Step, "Each") {
			continue
		}
		for _, x := range f.get(w.Correlation).Waits {
			cell := f.get(x.Correlation)
			f.job(cell.ID, "Read", "", map[string]any{"got": cell.Variables["cell"].(int64) * 10})
			f.replays(cell.ID)
		}
		f.replays(w.Correlation)
	}
	i = f.ended(i.ID, d, map[string]verify.Mock{"read": {Visits: []verify.VisitMock{{Output: map[string]any{"got": 10}}, {Output: map[string]any{"got": 20}}, {Output: map[string]any{"got": 30}}}}}, "S", "Each", "E")
	if fmt.Sprint(i.Variables["out"]) != "[[10 20] [30]]" {
		t.Fatal(i.Variables)
	}
	i = f.start(dep, vars)
	child := i.Waits[0].Correlation
	f.due(i.ID, "Late")
	f.ended(i.ID, d, map[string]verify.Mock{"read": {Seconds: 100, Output: map[string]any{"got": 1}}}, "S", "Each", "Late", "LE")
	if c := f.get(child); c.Status != "cancelled" {
		t.Fatal(c.Status)
	}
}

// Each pass of a loop completes the activity once and is undone once.
func TestCompensationInLoop(t *testing.T) {
	f := newFlow(t)
	d := yamlFlow("Rounds", "again: bool", `
    A: {type: job, worker: a, results: {again: bool}, undo: U, next: X}
    X: {type: choice, routes: [{when: again, next: A}, {next: Back}]}
    Back: {type: compensate, of: A, next: E}
    U: {type: job, worker: u}
    E: {type: end}
`)
	i := f.start(f.deploy(d), nil)
	f.job(i.ID, "A", "", map[string]any{"again": true})
	f.job(i.ID, "A", "", map[string]any{"again": false})
	f.job(i.ID, "U", "", nil)
	f.job(i.ID, "U", "", nil)
	f.ended(i.ID, d, map[string]verify.Mock{"a": {Visits: []verify.VisitMock{{Output: map[string]any{"again": true}}, {Output: map[string]any{"again": false}}}}, "u": {Output: map[string]any{}}},
		"S", "A", "X", "A", "X", "Back", "U", "U", "E")
}

func TestComputedMapping(t *testing.T) {
	f := newFlow(t)
	d := yamlFlow("Sum", "lines: array, total: number, first: string", `
    A: {type: job, worker: a, inputs: {sum: '= sum(lines.price) * 1.1', sku: '= lines[1].sku'}, results: {fee: number}, outputs: {total: '= fee + 0.2'}, next: E}
    E: {type: end}
`)
	i := f.start(f.deploy(d), map[string]any{"lines": []any{map[string]any{"price": 10, "sku": "K1"}, map[string]any{"price": 2.5, "sku": "K2"}}})
	if in := i.Waits[0].Input; in["sum"] != 13.75 || in["sku"] != "K1" {
		t.Fatal(in)
	}
	f.job(i.ID, "A", "", map[string]any{"fee": 0.1})
	i = f.ended(i.ID, d, map[string]verify.Mock{"a": {Output: map[string]any{"fee": 0.1}}}, "S", "A", "E")
	if i.Variables["total"] != 0.3 {
		t.Fatal(i.Variables)
	}
}
