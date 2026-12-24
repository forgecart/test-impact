// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"slices"
	"testing"
)

// What the reader cannot judge counts as a value that is read whole: where a
// type from outside the workspace stands in code, everything that this code
// is given is given away. TestSee executed the case's functions.
func TestAFieldReachesWhoGivesAValueToCodeThatIsNotKnown(t *testing.T) {
	t.Parallel()
	// others are the functions of libs/show, which read what they get.
	others := []string{"Whole", "Text", "Label", "Print", "Count", "Pair.Text", "Pair.First"}
	cases := []struct {
		name, see string
		// left are functions that TestSee did not execute.
		left []string
	}{
		// The checker infers no type of a generic function where one argument
		// has none.
		{"a generic function, beside an argument that is not known", "func See(b *box.Box) { publish(lru.Topic, b) }\n\nfunc publish[E any](topic string, e *E) { _ = fmt.Sprint(e) }\n", nil},
		{"a list to a generic function, beside one", "func See(w lru.Writer, list []box.Box) { write(w, list) }\n\nfunc write[E any](w lru.Writer, list []E) {\n\tfor _, e := range list {\n\t\t_ = fmt.Sprint(e)\n\t}\n}\n", nil},
		{"a function to a generic function, beside one", "func See(ctx lru.Context) { cached(ctx, \"b\", func() (box.Box, error) { return " + boxed + ", nil }) }\n\nfunc cached[E any](ctx lru.Context, key string, load func() (E, error)) {\n\te, _ := load()\n\t_ = fmt.Sprint(e)\n}\n", nil},
		{"an instance to a generic function, beside one", "func See(p show.Pair[box.Box]) { take(lru.Topic, p) }\n\nfunc take[E any](topic string, p show.Pair[E]) { _ = fmt.Sprint(p.A) }\n", others},
		{"a value whose method returns one, beside one", "type store struct{ n int }\n\nfunc (store) item() box.Box { return " + boxed + " }\n\nfunc See(s store) { take(lru.Topic, s) }\n\nfunc take[E any](topic string, s interface{ item() E }) { _ = fmt.Sprint(s.item()) }\n", nil},
		{"a value whose method a pointer has, beside one", "type store struct{ n int }\n\nfunc (*store) item() box.Box { return " + boxed + " }\n\nfunc See(s store) { take(lru.Topic, &s) }\n\nfunc take[E any](topic string, s interface{ item() E }) { _ = fmt.Sprint(s.item()) }\n", nil},
		{"a type to a generic function, beside one", "func See() { take[int, box.Box](lru.Topic) }\n\nfunc take[N, E any](topic N) { var e E; _ = fmt.Sprint(e) }\n", nil},
		{"an interface that a generic function asks for, beside one", "type inner struct{}\n\nfunc (inner) Size() int { return 1 }\n\ntype mix struct {\n\tbox.Box\n\tinner\n}\n\nfunc See(s show.Sized) bool { return is(lru.Topic, s, mix{}) }\n\nfunc is[E any](topic string, like E, l show.Labeled) bool {\n\t_, ok := l.(E)\n\treturn ok\n}\n", others},
		{"what a generic function returns, beside one", "type row[E any] struct{ box box.Box; e E }\n\nfunc wrap[E any](topic string, e E) row[E] { return row[E]{e: e} }\n\nfunc See() string { return show.Text(wrap(lru.Topic, 1)) }\n", nil},
		{"a variable of what one returns", "type row[E any] struct{ box box.Box; e E }\n\nfunc wrap[E any](topic string, e E) row[E] { return row[E]{e: e} }\n\nfunc See() string {\n\tr := wrap(lru.Topic, 1)\n\treturn show.Text(r)\n}\n", nil},
		{"the second result of one", "func both[E any](topic string, e E) (E, box.Box) { return e, " + boxed + " }\n\nfunc See() (v any) {\n\t_, v = both(lru.Topic, 1)\n\treturn v\n}\n", nil},
		{"what a method returns of what one returns", "type row[E any] struct{ e E }\n\nfunc (r row[E]) top() box.Box { return " + boxed + " }\n\nfunc wrap[E any](topic string, e E) row[E] { return row[E]{e: e} }\n\nfunc See() string { return show.Text(wrap(lru.Topic, 1).top()) }\n", nil},

		{"an instance of a type without methods to a generic function, beside one", "type pair[E any] struct{ a E }\n\nfunc See(p pair[box.Box]) { take(lru.Topic, p) }\n\nfunc take[E any](topic string, p pair[E]) { _ = fmt.Sprint(p.a) }\n", nil},
		{"an interface without a name, whose method is not exported, beside one", "func See(s interface{ item() box.Box }) { take(lru.Topic, s) }\n\nfunc take[E any](topic string, s interface{ item() E }) { _ = fmt.Sprint(s.item()) }\n", nil},
		{"a type by what its method returns, beside a type that is not known", "type store struct{ n int }\n\nfunc (store) item() box.Box { return " + boxed + " }\n\nfunc See() { take[lru.Key, store](lru.First()) }\n\nfunc take[K any, S interface{ item() E }, E any](k K) { var s S; _ = fmt.Sprint(s.item()) }\n", nil},

		{"a generic method, beside one", "type store struct{ n int }\n\nfunc (store) show[E any](topic string, e E) string { return fmt.Sprint(e) }\n\nfunc See(s store, b box.Box) string { return s.show(lru.Topic, b) }\n", nil},
		{"a type to a generic method, beside one", "type store struct{ n int }\n\nfunc (store) show[N, E any](topic N) { var e E; _ = fmt.Sprint(e) }\n\nfunc See(s store) { s.show[int, box.Box](lru.Topic) }\n", nil},

		// An instance by a type from outside has no type.
		{"an instance by a type that is not known", "type cache[K comparable, E any] struct{ last box.Box; all map[K]E }\n\nfunc See() string { return show.Text(cache[lru.Key, int]{}) }\n", nil},
		{"a field of an instance by one", "type cache[K comparable, E any] struct{ last box.Box; all map[K]E }\n\nfunc See(c *cache[lru.Key, int]) string { return show.Text(c.last) }\n", nil},
		{"a field that is an instance by one", "type cache[K comparable, E any] struct{ last box.Box; all map[K]E }\n\nfunc See() string {\n\ttype held struct{ cache cache[lru.Key, int] }\n\treturn show.Text(held{}.cache)\n}\n", nil},
		{"what a method returns of an instance by one", "type cache[K comparable, E any] struct{ all map[K]E }\n\nfunc (c cache[K, E]) first() box.Box { return " + boxed + " }\n\nfunc See(c cache[lru.Key, int]) string { return show.Text(c.first()) }\n", nil},
		{"an instance by a type that is made of one that is not known", "func See(data []byte) { lru.Decode[map[lru.Key]box.Box](data) }\n", nil},
		{"an instance by a function type that takes one", "func See() { lru.Handle[func(lru.Key, *box.Box) error]() }\n", nil},
		{"an instance by a list of functions without a name", "func See() { lru.Handle[[]interface{ Get(lru.Key) box.Box }]() }\n", nil},
		{"an instance by a struct type without a name", "func See() { lru.Handle[struct{ key lru.Key; box, lid box.Box }]() }\n", nil},

		{"a method that takes an instance of a type that is not known", "func See() { var s interface{ Put(lru.Cell[box.Box]) }; _ = s }\n", nil},
		{"an interface type that embeds one", "func See() { var s interface{ lru.Getter[box.Box] }; _ = s }\n", nil},

		// The workspace gives a type from outside a name of its own.
		{"another name of a type that is not known", "type value = lru.Value\n\nfunc See(b box.Box) value { return b }\n", nil},
		{"a type made of one that is not known", "type value lru.Value\n\nfunc See(b box.Box) value { return b }\n", nil},
		{"a name of a name of one", "type value = first\n\ntype first = lru.Value\n\nfunc See(b box.Box) { var v value = b; _ = v }\n", nil},
		{"an interface type made of one", "type value interface{ lru.Value }\n\nfunc See(b box.Box) value { return b }\n\nfunc text(v value) string { return fmt.Sprint(v) }\n", nil},
		{"an argument of a type made of one", "type value lru.Value\n\nfunc See(b box.Box) { take(b) }\n\nfunc take(v value) {}\n", nil},
		{"the rest of the arguments of one", "type value lru.Value\n\nfunc See(b box.Box) { take(1, b) }\n\nfunc take(list ...value) {}\n", nil},
		{"a field of a type made of one", "type value lru.Value\n\ntype row struct{ v value }\n\nfunc See(b box.Box) row { return row{v: b} }\n", nil},
		{"a field without its key", "type value lru.Value\n\ntype row struct{ n int; v value }\n\nfunc See(b box.Box) row { return row{1, b} }\n", nil},
		{"an element of a list of one", "type value lru.Value\n\nfunc See(b box.Box) []value { return []value{b} }\n", nil},
		{"an element of a map of one", "type value lru.Value\n\nfunc See(b box.Box) map[string]value { return map[string]value{\"b\": b} }\n", nil},
		{"a key of a map of one", "type value lru.Value\n\nfunc See(b box.Box) map[value]int { return map[value]int{b: 1} }\n", nil},
		{"a value sent to a channel of one", "type value lru.Value\n\nfunc See(c chan value, b box.Box) { c <- b }\n", nil},
		{"a value assigned to one", "type value lru.Value\n\nvar last value\n\nfunc See(b box.Box) { last = b }\n", nil},
		{"a value appended to a list of one", "type value lru.Value\n\nfunc See(list []value, b box.Box) []value { return append(list, b) }\n", nil},
		{"a list that is one", "type list lru.List\n\nfunc See(b box.Box) list { return list{b} }\n", nil},
		{"a map that is one", "type set lru.Set\n\nfunc See(s set, b box.Box) { s[b] = true }\n", nil},
		{"a function that is one", "type handler lru.Handler\n\nfunc See(h handler, b box.Box) { h(b) }\n", nil},
		{"a conversion to one", "type value lru.Value\n\nfunc See(b box.Box) { _ = lru.Show(value(b)) }\n", nil},
		{"a type parameter of a constraint that is not known", "func See(b box.Box) string { return text(b) }\n\nfunc text[E lru.Constraint](e E) string { return fmt.Sprint(e) }\n", nil},
		{"a method of a type of the standard library that is not written down", "func See(p *atomic.Pointer[box.Box]) { p.Newer() }\n", nil},
		{"a type of the standard library", "type value = driver.Value\n\nfunc (r row) Value() (value, error) { return r.b, nil }\n\ntype row struct{ b box.Box }\n\nfunc See(r row) (value, error) { return r.Value() }\n", nil},

		// A generic function from outside is taken for one that takes a Box.
		{"a function that is not known as an argument", "func See(b box.Box) string { return apply(b, lru.Show) }\n\nfunc apply(b box.Box, show func(box.Box) string) string { return show(b) }\n", nil},
		{"one as a variable", "func See(b box.Box) string {\n\tvar show func(box.Box) string = lru.Show\n\treturn show(b)\n}\n", nil},
		{"one as a field", "type row struct{ show func(*box.Box) string }\n\nfunc See(b *box.Box) string { return row{show: lru.Show}.show(b) }\n", nil},
		{"one as a result", "func See() func(box.Box) string { return lru.Show }\n", nil},
		{"one of a type with a name", "type shower func(box.Box) string\n\nfunc See(b box.Box) string {\n\tvar show shower\n\tshow = lru.Show\n\treturn show(b)\n}\n", nil},
		{"one for a generic function", "func See(list []box.Box) { each[box.Box](list, lru.Show) }\n\nfunc each[E any](list []E, show func(E) string) { _ = show(list[0]) }\n", nil},
		{"one for a function of the standard library", "func See(list []box.Box) { slices.SortFunc(list, lru.Compare) }\n", nil},

		// A type may have what one from outside has that it embeds.
		{"a field of a type that is not known, which the type embeds", "type row struct{ lru.Base }\n\nfunc See(b box.Box) row { return row{Extra: b} }\n", nil},
		{"an interface that a value is asked for, which embeds one", "type inner struct{}\n\nfunc (inner) Size() int { return 1 }\n\ntype mix struct {\n\tbox.Box\n\tinner\n}\n\ntype sized interface{ lru.Sized }\n\nfunc See() bool { return is(mix{}) }\n\nfunc is(l show.Labeled) bool {\n\t_, ok := l.(sized)\n\treturn ok\n}\n", others},

		// Code beside something that is not known.
		{"an element that is appended to a list that is not known", "func See(b box.Box) any { return append(lru.Entries(), b) }\n", nil},
		{"an element that is appended beside one", "func See(b box.Box) []any { return append([]any{}, lru.First(), b) }\n", nil},
		{"a list that a value which is not known is appended to", "func See(list []box.Box) string { return show.Text(append(list, lru.First())) }\n", nil},
		{"a variable for a list that one is appended to", "func See(list []box.Box) string {\n\tall := append(list, lru.First())\n\treturn fmt.Sprint(all)\n}\n", nil},
		{"a key in a literal of a map that is not known", "func See(b box.Box) any { return lru.Set{b: true} }\n", nil},
		{"a key without its type in a literal of one", "func See() any { return lru.Boxes{{Name: \"b\"}: true, " + boxed + ": true} }\n", nil},
		{"a call in such a key", "func See(b box.Box) any { return lru.Set{fmt.Sprint(b): true} }\n", nil},
		{"a call in the key of a map", "func See(b box.Box) map[string]int { return map[string]int{fmt.Sprint(b): 1} }\n", nil},
		{"a value beside a key that is not known", "func See(b box.Box) map[string]any { return map[string]any{lru.Name: b} }\n", nil},
		{"a value in a value beside a key that is not known", "func See(b box.Box) map[string]any { return map[string]any{lru.Name: []any{1, b}} }\n", nil},
		{"a call beside a key that is not known", "func See(b box.Box) map[string]string { return map[string]string{lru.Name: fmt.Sprint(b)} }\n", nil},
		{"a generic function beside a key that is not known", "func See(b box.Box) map[string]string { return map[string]string{lru.Name: show.Print(b)} }\n", []string{"Whole", "Text", "Label", "Count", "Pair.Text", "Pair.First"}},
		{"what a call returns beside a key that is not known", "func See() map[string]string { return map[string]string{lru.Name: show.Text(first(lru.Size))} }\n\nfunc first(n int) box.Box { return " + boxed + " }\n", others},
		{"a field of what a call returns beside a key that is not known", "type held struct{ box box.Box }\n\nfunc See() map[string]string { return map[string]string{lru.Name: show.Text(first(lru.Size).box)} }\n\nfunc first(n int) held { return held{} }\n", others},
		{"a literal with a value that is not known, beside such a key", "func See() map[string]any { return map[string]any{lru.Name: box.Box{Name: lru.Name}} }\n", nil},
		{"a pointer to one", "func See() map[string]any { return map[string]any{lru.Name: &box.Box{Name: lru.Name}} }\n", nil},
		{"a literal in parentheses", "func See() map[string]any { return map[string]any{lru.Name: (box.Box{Name: lru.Name})} }\n", nil},
		{"an element at a place that is not known, beside such a key", "func See(list []box.Box) map[string]any { return map[string]any{lru.Name: list[lru.Size]} }\n", nil},
		{"an element by a key that is not known, beside such a key", "func See(m map[lru.Key]box.Box) map[string]any { return map[string]any{lru.Name: m[lru.Name]} }\n", nil},
		{"a part of a list, beside such a key", "func See(list []box.Box) map[string]any { return map[string]any{lru.Name: list[lru.Size:]} }\n", nil},
		{"a list that is made, beside such a key", "func See() map[string]any { return map[string]any{lru.Name: make([]box.Box, lru.Size)} }\n", nil},
		{"a list that grows, beside such a key", "func See(list []box.Box) map[string]any { return map[string]any{lru.Name: append(list, box.Box{Name: lru.Name})} }\n", nil},
		{"a field of an element, beside such a key", "type held struct{ box box.Box }\n\nfunc See(list []held) map[string]any { return map[string]any{lru.Name: list[lru.Size].box} }\n", nil},
		{"what a pointer points to, beside such a key", "func See(list []*box.Box) map[string]any { return map[string]any{lru.Name: *list[lru.Size]} }\n", nil},
		{"what a method returns, beside such a key", "type store struct{ n int }\n\nfunc (store) at(n int) box.Box { return " + boxed + " }\n\nfunc See(s store) map[string]any { return map[string]any{lru.Name: s.at(lru.Size)} }\n", nil},
		{"what a call of a call returns, beside such a key", "func See() map[string]string { return map[string]string{lru.Name: show.Print(second(both(lru.Size)))} }\n\nfunc both(n int) (int, box.Box) { return n, " + boxed + " }\n\nfunc second(n int, v any) string { return \"\" }\n", others},
		{"what a channel gives, beside such a key", "func See(list []chan box.Box) map[string]any { return map[string]any{lru.Name: <-list[lru.Size]} }\n", nil},
		{"a conversion of what is not known, beside such a key", "type held []box.Box\n\nfunc See() map[string]any { return map[string]any{lru.Name: held(lru.First())} }\n", nil},

		// Where a value that is not known is none of a type, code gets an empty
		// one of the type.
		{"an empty value of an assertion", "func See() string {\n\tb, _ := lru.First().(box.Box)\n\treturn fmt.Sprint(b)\n}\n", nil},
		{"one of a variable", "func See() string {\n\tvar b, ok = (lru.First()).(box.Box)\n\treturn fmt.Sprint(b, ok)\n}\n", nil},
		{"one of an assignment", "func See() (v any) {\n\tv, _ = lru.First().(box.Box)\n\treturn v\n}\n", nil},
		{"one that is returned", "func See() string {\n\tb, _ := first()\n\treturn fmt.Sprint(b)\n}\n\nfunc first() (box.Box, bool) {\n\tb, ok := lru.First().(box.Box)\n\treturn b, ok\n}\n", nil},
		{"one of a list of two", "func See() string {\n\tlist, _ := lru.First().([2]box.Box)\n\treturn fmt.Sprint(list[0])\n}\n", nil},
		{"one of a type that holds one", "type held struct{ box box.Box }\n\nfunc See() string {\n\th, _ := lru.First().(held)\n\treturn fmt.Sprint(h.box)\n}\n", nil},
		{"one that a map without elements gives", "func See() string {\n\tm, _ := lru.First().(map[string]box.Box)\n\treturn fmt.Sprint(m[\"b\"])\n}\n", nil},
		{"one of a type parameter", "func See() string { return first[box.Box]() }\n\nfunc first[E any]() string {\n\te, _ := lru.First().(E)\n\treturn fmt.Sprint(e)\n}\n", nil},
		{"a program beside a key that is not known", "func See(b box.Box) map[string]any { return map[string]any{lru.Name: exec.Command(b.Name)} }\n", nil},
		{"a function beside a key that is not known", "func See(b box.Box) string {\n\ttexts := map[string]func(box.Box) string{lru.Name: func(b box.Box) string { return fmt.Sprint(b) }}\n\treturn texts[\"b\"](b)\n}\n", nil},
		{"one with something that is not known", "func See(b box.Box) string {\n\ttexts := map[string]func(box.Box) string{lru.Name: func(b box.Box) string {\n\t\t_ = lru.Size\n\t\tc := b\n\t\treturn fmt.Sprint(c)\n\t}}\n\treturn texts[\"b\"](b)\n}\n", nil},
		{"a key that is deleted of a map that is not known", "func See(b box.Box) { delete(lru.Cache, b) }\n", nil},
		{"a value of the bytes of a file", "func See() string {\n\tdata, _ := os.ReadFile(\"b\")\n\treturn (*box.Box)(unsafe.Pointer(&data[0])).Name\n}\n", nil},
		{"a call of a function that is not known", "func See(f lru.Func, b box.Box) { f(b) }\n", nil},
		{"a call of the result of one", "func See(b box.Box) { lru.Logger(\"b\")(b) }\n", nil},
		{"a value for a function by a comma more", "func See(b box.Box) { lru.Put(both(b)) }\n\nfunc both(b box.Box) (int, box.Box) { return 1, b }\n", nil},
		{"a comparison with a value that is not known", "func See(l show.Labeled) bool {\n\tl = " + boxed + "\n\treturn l == lru.First()\n}\n", others},
		{"a switch over a value that is not known", "func See(b box.Box) bool {\n\tl := show.Labeled(b)\n\tswitch lru.First() {\n\tcase l:\n\t\treturn true\n\t}\n\treturn false\n}\n", others},
		{"a value that is given on by an assertion of one that is not known", "func See(b box.Box) { lru.First().(interface{ Take(v any) }).Take(b) }\n", nil},

		// What a type parameter stands for is made of one kind of type.
		{"a key of a map that a type parameter stands for", "func See(b box.Box) { count(map[any]int{}, b) }\n\nfunc count[M ~map[any]int](m M, b box.Box) { m[b]++ }\n", others},
		{"an element of a list that a type parameter stands for", "func See(b box.Box) { _ = keep([]any{}, b) }\n\nfunc keep[S ~[]any](list S, b box.Box) S { return append(list, b) }\n", others},
		{"an element in a literal of one", "func See(b box.Box) { _ = keep[[]any](b) }\n\nfunc keep[S ~[]any](b box.Box) S { return S{b} }\n", others},
		{"a value sent to a channel that a type parameter stands for", "func See(b box.Box) { send(make(chan any, 1), b) }\n\nfunc send[C ~chan any](c C, b box.Box) { c <- b }\n", others},
		{"a call of a function that a type parameter stands for", "func See(b box.Box) { call(func(any) {}, b) }\n\nfunc call[F ~func(any)](f F, b box.Box) { f(b) }\n", others},
		{"another name of a generic type that is not known", "type cache[E any] = lru.Cache[string, E]\n\nfunc See() { var c cache[box.Box]; c.Load() }\n", nil},

		// Who gets a value comes to others by its methods, and by functions.
		{"an interface whose method returns one", "type shelf interface{ Top() box.Box }\n\nfunc See(s shelf) { lru.Render(s) }\n", nil},
		{"an interface without a name whose method returns one", "func See(s interface{ Top() *box.Box }) { lru.Render(s) }\n", nil},
		{"a type that holds a function which returns one", "type row struct{ load func() box.Box }\n\nfunc See(r row) { lru.Render(r) }\n", nil},
		{"a type that holds a function which takes one", "type row struct{ save func(*box.Box) }\n\nfunc See(r row) { lru.Render(r) }\n", nil},
		{"a list of functions", "func See(list []func(box.Box)) { lru.Render(list) }\n", nil},
		{"a pointer to a function", "func See(f *func() box.Box) { lru.Render(f) }\n", nil},
		{"a map of functions", "func See(m map[string]func() []box.Box) { lru.Render(m) }\n", nil},

		{"what a function returns in one that returns something else", "func See(b box.Box) string {\n\tload := func() any { return b }\n\treturn show.Print(load())\n}\n", others},

		// How much room a value takes.
		{"how many elements a list has room for", "func See(list []box.Box) int { return cap(append(list, " + boxed + ")) }\n", nil},
		{"what a benchmark says of the memory", "func See(r testing.BenchmarkResult, b box.Box) int64 { return r.AllocedBytesPerOp() + int64(len(b.Name)) }\n", nil},
		{"the memory that a benchmark took", "func See(r testing.BenchmarkResult, b box.Box) uint64 { return r.MemBytes + uint64(len(b.Name)) }\n", nil},
		{"how often a benchmark asked for memory", "func See(r testing.BenchmarkResult, b box.Box) uint64 { return r.MemAllocs + uint64(len(b.Name)) }\n", nil},
		{"what a benchmark says of the memory, as a text", "func See(r testing.BenchmarkResult, b box.Box) string { return r.MemString() + b.Name }\n", nil},
		{"what the runtime says of the memory", "func See(b box.Box) uint64 {\n\tvar stats runtime.MemStats\n\truntime.ReadMemStats(&stats)\n\treturn stats.Mallocs + uint64(len(b.Name))\n}\n", nil},
		{"what somebody else read of it", "func See(stats *runtime.MemStats, b box.Box) uint64 { return stats.Mallocs + uint64(len(b.Name)) }\n", nil},

		// No recording holds what another process executes.
		{"a program by its path", "func See(b box.Box) error { return exec.Command(\"bin/show\", b.Name).Run() }\n", nil},
		{"a program by a name that the code makes", "func See(b box.Box) error { return exec.Command(b.Name).Run() }\n", nil},
		{"a program for a while", "func See(ctx context.Context, bin string, b box.Box) error { return exec.CommandContext(ctx, bin, b.Name).Run() }\n", nil},
		{"a program by a name alone", "func See(b box.Box) error { return exec.Command(\"orders\", b.Name).Run() }\n", nil},
		{"a program that is written down", "func See(b box.Box) error { return (&exec.Cmd{Path: b.Name}).Run() }\n", nil},
		{"one that is made field by field", "func See(b box.Box) error {\n\tvar c exec.Cmd\n\tc.Path = b.Name\n\treturn c.Run()\n}\n", nil},
		{"one that is made empty", "func See(b box.Box) error {\n\tc := new(exec.Cmd)\n\tc.Path = b.Name\n\treturn c.Run()\n}\n", nil},
		{"a program that the system starts", "func See(b box.Box) { _, _ = os.StartProcess(b.Name, nil, nil) }\n", nil},
		{"the function that starts one", "func See(b box.Box) error {\n\tstart := exec.Command\n\treturn start(b.Name).Run()\n}\n", nil},
		{"tests in a child process, by a flag that the code joins", "func See(b box.Box) { lru.Start(\"-test.\" + \"run\", b.Name) }\n", nil},
		{"tests in a child process, by a constant", "func See(b box.Box) {\n\tconst run = \"-test.run=Child\"\n\tlru.Start(run, b.Name)\n}\n", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, plan := wholePicks(t, wholeInput(t, c.see, nil, c.left...))
			if !slices.Equal(got, []string{"TestSee"}) {
				t.Errorf("picked %q, want TestSee alone; the plan says %q", got, plan.Notes)
			}
		})
	}
}

// Code beside something from outside that is given no value of the type:
// nobody reads a Box whole.
func TestAFieldReachesNobodyBesideCodeThatIsNotKnown(t *testing.T) {
	t.Parallel()
	others := []string{"Whole", "Text", "Label", "Print", "Count", "Pair.Text", "Pair.First"}
	cases := []struct {
		name, see string
		left      []string
	}{
		{"a field beside an argument that is not known", "func See(b *box.Box) { publish(lru.Topic, b.Name) }\n\nfunc publish[E any](topic string, e E) { _ = fmt.Sprint(e) }\n", nil},
		{"a call that takes it, and one that is not known", "func See(b box.Box) { lru.Put(name(b)) }\n\nfunc name(b box.Box) string { return b.Name }\n", nil},
		{"a field beside a key that is not known", "func See(b box.Box) map[string]any { return map[string]any{lru.Name: b.Name} }\n", nil},
		{"a value of the type beside a key that is not known", "func See(b box.Box) map[string]box.Box { return map[string]box.Box{lru.Name: b} }\n", nil},
		{"a value that is not known, assigned to it", "func See() string {\n\tvar b box.Box\n\tb = lru.First()\n\treturn b.Name\n}\n", nil},
		{"a value that is not known, by its type", "func See() string { return lru.First().(box.Box).Name }\n", nil},
		{"a value that is not known by its type, beside a key that is not known", "func See() map[string]any { return map[string]any{lru.Name: lru.First().(*box.Box)} }\n", nil},
		{"a function that is not known, which takes none", "func See(b box.Box) string { return apply(b, lru.Upper) }\n\nfunc apply(b box.Box, change func(string) string) string { return change(b.Name) }\n", nil},
		{"a method of an interface type that a value which is not known is asked for", "func See(b box.Box) string {\n\tif named, ok := lru.First().(interface{ Named(n int) string }); ok {\n\t\treturn named.Named(1)\n\t}\n\treturn b.Name\n}\n", nil},
		{"a function beside a key that is not known", "var texts = map[string]func(box.Box) string{lru.Name: func(b box.Box) string { return b.Name }}\n\nfunc See(b box.Box) string { return texts[\"b\"](b) }\n", others},
		{"what is taken of a value from outside that a type holds", "type service struct {\n\tclient *lru.Client\n\tbox    box.Box\n}\n\nfunc See(s *service) any {\n\tv, err := s.client.Get(s.box.Name)\n\tif err != nil {\n\t\treturn s.client.Limits[1].Name\n\t}\n\treturn v\n}\n", nil},
		{"a map with keys that are not known", "func See(m map[lru.Key]box.Box) (name string) {\n\tfor key := range m {\n\t\tname += m[key].Name\n\t}\n\treturn name\n}\n", nil},
		{"a value of a context, by its type", "type key struct{}\n\nfunc See(ctx context.Context) string { return ctx.Value(key{}).(*box.Box).Name }\n", nil},
		{"an interface that a value of a context is, or is not", "type key struct{}\n\nfunc See(ctx context.Context) string {\n\tif l, ok := ctx.Value(key{}).(show.Labeled); ok {\n\t\treturn l.Label()\n\t}\n\treturn \"\"\n}\n", others},
		{"an argument that is not known beside it", "func See(b box.Box) string { return name(b, lru.Size) }\n\nfunc name(b box.Box, n int) string { return b.Name[:n] }\n", nil},
		{"a field of what a call returns beside a key that is not known", "func See() map[string]string { return map[string]string{lru.Name: first(lru.Size).Name} }\n\nfunc first(n int) box.Box { return " + boxed + " }\n", nil},
		{"the name of a field in a literal of a type that is not known", "func See(b box.Box) any { return lru.Options{Name: b.Name} }\n", nil},
		{"a method that a type has of one that is not known", "type held struct {\n\tlru.Base\n\tbox box.Box\n}\n\nfunc See(h held) string {\n\th.Touch()\n\treturn h.box.Name\n}\n", nil},
		{"a method that an interface type has of one", "type store interface {\n\tlru.Store\n\tBox() box.Box\n}\n\nfunc See(s store) string {\n\ts.Touch()\n\treturn s.Box().Name\n}\n", nil},
		{"a conversion to a type of the same fields", "type view box.Box\n\nfunc See(b box.Box) string { return view(b).Name }\n", nil},
		{"a list that a type parameter stands for", "func See(list []box.Box, b box.Box) { _ = keep(list, b) }\n\nfunc keep[S ~[]box.Box](list S, b box.Box) S { return append(list, b) }\n", nil},
		{"a constant with the flag of a child process, which nobody uses", "const run = \"-test.run=Child\"\n\nfunc See(b box.Box) string {\n\tconst again = run + \"$\"\n\treturn b.Name\n}\n", nil},
		{"a program that somebody else made", "type runner struct{ c *exec.Cmd }\n\nfunc See(c *exec.Cmd, b box.Box) error {\n\tc.Args = append(c.Args, b.Name)\n\treturn runner{c}.c.Run()\n}\n", nil},
		{"an interface without a name that is given on as what it is", "func See(s interface{ Top() box.Box }) string { return top(s) }\n\nfunc top(s interface{ Top() box.Box }) string { return s.Top().Name }\n", nil},
		{"a value that is not known, appended to a list of it", "func See(list []box.Box) (all []box.Box) {\n\tall = append(list, box.Box{Name: lru.Name})\n\treturn all\n}\n", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, plan := wholePicks(t, wholeInput(t, c.see, nil, c.left...))
			if !slices.Equal(got, []string{"TestNames"}) {
				t.Errorf("picked %q, want TestNames alone; the plan says %q", got, plan.Notes)
			}
		})
	}
}
