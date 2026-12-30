package main

import (
	"hash/fnv"
	"math/rand/v2"
	"sync/atomic"
)

// rnd is the randomness of the games (distractors, order, pattern length). Normally the global
// source; while the banks for the app are built it is seeded per task, so the same games give the
// same bank and its version changes only when a game changes. Banks are built before the server
// serves (and tests run one at a time), so nothing else draws from it meanwhile.
var rnd taskRandom

type taskRandom struct{ seeded atomic.Pointer[rand.Rand] }

func (t *taskRandom) IntN(n int) int {
	if r := t.seeded.Load(); r != nil {
		return r.IntN(n)
	}
	return rand.IntN(n)
}

func (t *taskRandom) Perm(n int) []int {
	if r := t.seeded.Load(); r != nil {
		return r.Perm(n)
	}
	return rand.Perm(n)
}

func (t *taskRandom) Shuffle(n int, swap func(i, j int)) {
	if r := t.seeded.Load(); r != nil {
		r.Shuffle(n, swap)
		return
	}
	rand.Shuffle(n, swap)
}

// seeded runs f with randomness fixed by key and n.
func seeded[T any](key string, n uint64, f func() T) T {
	h := fnv.New64a()
	h.Write([]byte(key))
	rnd.seeded.Store(rand.New(rand.NewPCG(h.Sum64(), n)))
	defer rnd.seeded.Store(nil)
	return f()
}
