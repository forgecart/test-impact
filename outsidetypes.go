// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

// outsideTypes are the parts of the standard library, by import path, that
// give away no value and read none by its type. A value comes back from them
// with its type.
//
// An int stands for a value that a function reads, or prints, without a
// consequence for a test: two values that are deeply equal stay so when their
// type gains a field, errors.As only sets its target, and what a test logs
// decides nothing (but a testing.TB may be one of the workspace's own, that
// keeps the text). A value that is kept for who has its key comes back as an
// interface that has a name here, stored: who reads one of these whole is
// seen. And the name of a type tells nothing of its fields. What is not
// written down reads a value whole. A package that is written down empty is
// one whose names the reader asks for (codeReader.from).
var outsideTypes = map[string]string{
	"cmp": `package cmp
type Ordered interface { ~int | ~int8 | ~int16 | ~int32 | ~int64 | ~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~uintptr | ~float32 | ~float64 | ~string }
func Compare[T Ordered](x, y T) int
func Less[T Ordered](x, y T) bool
func Or[T comparable](vals ...T) T`,
	"errors": `package errors
func As(err error, target int) bool
func AsType[E error](err error) (E, bool)
func Is(err, target error) bool
func Join(errs ...error) error
func New(text string) error
func Unwrap(err error) error`,
	"iter": `package iter
type Seq[V any] func(yield func(V) bool)
type Seq2[K, V any] func(yield func(K, V) bool)
func Pull[V any](seq Seq[V]) (next func() (V, bool), stop func())
func Pull2[K, V any](seq Seq2[K, V]) (next func() (K, V, bool), stop func())`,
	"maps": `package maps
import "iter"
func All[Map ~map[K]V, K comparable, V any](m Map) iter.Seq2[K, V]
func Clone[M ~map[K]V, K comparable, V any](m M) M
func Collect[K comparable, V any](seq iter.Seq2[K, V]) map[K]V
func Copy[M1 ~map[K]V, M2 ~map[K]V, K comparable, V any](dst M1, src M2)
func DeleteFunc[M ~map[K]V, K comparable, V any](m M, del func(K, V) bool)
func Equal[M1, M2 ~map[K]V, K, V comparable](m1 M1, m2 M2) bool
func EqualFunc[M1 ~map[K]V1, M2 ~map[K]V2, K comparable, V1, V2 any](m1 M1, m2 M2, eq func(V1, V2) bool) bool
func Insert[Map ~map[K]V, K comparable, V any](m Map, seq iter.Seq2[K, V])
func Keys[Map ~map[K]V, K comparable, V any](m Map) iter.Seq[K]
func Values[Map ~map[K]V, K comparable, V any](m Map) iter.Seq[V]`,
	"os":      `package os`,
	"os/exec": `package exec`,
	"plugin":  `package plugin`,
	"reflect": `package reflect
type about[T any] struct { of T }
func (about[T]) Name() string
func (about[T]) PkgPath() string
func (about[T]) String() string
func DeepEqual(x, y int) bool
func TypeFor[T any]() about[T]`,
	"runtime/metrics": `package metrics`,
	"slices": `package slices
import ("cmp"; "iter")
func All[Slice ~[]E, E any](s Slice) iter.Seq2[int, E]
func AppendSeq[Slice ~[]E, E any](s Slice, seq iter.Seq[E]) Slice
func Backward[Slice ~[]E, E any](s Slice) iter.Seq2[int, E]
func BinarySearch[S ~[]E, E cmp.Ordered](x S, target E) (int, bool)
func BinarySearchFunc[S ~[]E, E, T any](x S, target T, cmp func(E, T) int) (int, bool)
func Chunk[Slice ~[]E, E any](s Slice, n int) iter.Seq[Slice]
func Clip[S ~[]E, E any](s S) S
func Clone[S ~[]E, E any](s S) S
func Collect[E any](seq iter.Seq[E]) []E
func Compact[S ~[]E, E comparable](s S) S
func CompactFunc[S ~[]E, E any](s S, eq func(E, E) bool) S
func Compare[S ~[]E, E cmp.Ordered](s1, s2 S) int
func CompareFunc[S1 ~[]E1, S2 ~[]E2, E1, E2 any](s1 S1, s2 S2, cmp func(E1, E2) int) int
func Concat[S ~[]E, E any](slices ...S) S
func Contains[S ~[]E, E comparable](s S, v E) bool
func ContainsFunc[S ~[]E, E any](s S, f func(E) bool) bool
func Delete[S ~[]E, E any](s S, i, j int) S
func DeleteFunc[S ~[]E, E any](s S, del func(E) bool) S
func Equal[S ~[]E, E comparable](s1, s2 S) bool
func EqualFunc[S1 ~[]E1, S2 ~[]E2, E1, E2 any](s1 S1, s2 S2, eq func(E1, E2) bool) bool
func Grow[S ~[]E, E any](s S, n int) S
func Index[S ~[]E, E comparable](s S, v E) int
func IndexFunc[S ~[]E, E any](s S, f func(E) bool) int
func Insert[S ~[]E, E any](s S, i int, v ...E) S
func IsSorted[S ~[]E, E cmp.Ordered](x S) bool
func IsSortedFunc[S ~[]E, E any](x S, cmp func(a, b E) int) bool
func Max[S ~[]E, E cmp.Ordered](x S) E
func MaxFunc[S ~[]E, E any](x S, cmp func(a, b E) int) E
func Min[S ~[]E, E cmp.Ordered](x S) E
func MinFunc[S ~[]E, E any](x S, cmp func(a, b E) int) E
func Repeat[S ~[]E, E any](x S, count int) S
func Replace[S ~[]E, E any](s S, i, j int, v ...E) S
func Reverse[S ~[]E, E any](s S)
func Sort[S ~[]E, E cmp.Ordered](x S)
func Sorted[E cmp.Ordered](seq iter.Seq[E]) []E
func SortedFunc[E any](seq iter.Seq[E], cmp func(E, E) int) []E
func SortedStableFunc[E any](seq iter.Seq[E], cmp func(E, E) int) []E
func SortFunc[S ~[]E, E any](x S, cmp func(a, b E) int)
func SortStableFunc[S ~[]E, E any](x S, cmp func(a, b E) int)
func Values[Slice ~[]E, E any](s Slice) iter.Seq[E]`,
	"sort": `package sort
func Slice(x int, less func(i, j int) bool)
func SliceIsSorted(x int, less func(i, j int) bool) bool
func SliceStable(x int, less func(i, j int) bool)`,
	"sync": `package sync
type stored interface { stored() }
type Map struct { of stored }
func (*Map) Clear()
func (*Map) CompareAndDelete(key, old stored) (deleted bool)
func (*Map) CompareAndSwap(key, old, new stored) (swapped bool)
func (*Map) Delete(key stored)
func (*Map) Load(key stored) (value stored, ok bool)
func (*Map) LoadAndDelete(key stored) (value stored, loaded bool)
func (*Map) LoadOrStore(key, value stored) (actual stored, loaded bool)
func (*Map) Range(f func(key, value stored) bool)
func (*Map) Store(key, value stored)
func (*Map) Swap(key, value stored) (previous stored, loaded bool)
func OnceFunc(f func()) func()
func OnceValue[T any](f func() T) func() T
func OnceValues[T1, T2 any](f func() (T1, T2)) func() (T1, T2)`,
	"sync/atomic": `package atomic
type Pointer[T any] struct { v *T }
func (x *Pointer[T]) CompareAndSwap(old, new *T) (swapped bool)
func (x *Pointer[T]) Load() *T
func (x *Pointer[T]) Store(val *T)
func (x *Pointer[T]) Swap(new *T) (old *T)`,
	"syscall": `package syscall`,
	"testing": `package testing
import ("context"; "io")
type common struct{}
func (*common) Error(args ...int)
func (*common) Errorf(format string, args ...int)
func (*common) Fatal(args ...int)
func (*common) Fatalf(format string, args ...int)
func (*common) Log(args ...int)
func (*common) Logf(format string, args ...int)
func (*common) Skip(args ...int)
func (*common) Skipf(format string, args ...int)
type B struct{ common }
type F struct{ common }
type T struct{ common }
type TB interface {
	ArtifactDir() string
	Attr(key, value string)
	Chdir(dir string)
	Cleanup(func())
	Context() context.Context
	Error(args ...any)
	Errorf(format string, args ...any)
	Fail()
	FailNow()
	Failed() bool
	Fatal(args ...any)
	Fatalf(format string, args ...any)
	Helper()
	Log(args ...any)
	Logf(format string, args ...any)
	Name() string
	Output() io.Writer
	Setenv(key, value string)
	Skip(args ...any)
	SkipNow()
	Skipf(format string, args ...any)
	Skipped() bool
	TempDir() string
}`,
}
