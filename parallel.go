package solarpv

import (
	"context"
	"runtime"
	"sync"
	"sync/atomic"
)

// blockSize is how many moments a worker takes at once: about a millisecond of
// work, so that a context can stop it soon.
const blockSize = 128

// parallel calls work for 0 up to count, each exactly once. A panic in work comes
// back in the goroutine of the caller, who can recover from it.
func parallel(ctx context.Context, count, workers int, work func(i int)) error {
	return parallelBlocks(ctx, count, blockSize, workers, work)
}

// parallelBlocks is parallel for work of another length, with so many calls at once.
func parallelBlocks(ctx context.Context, count, block, workers int, work func(i int)) error {
	if workers <= 0 {
		workers = runtime.GOMAXPROCS(0)
	}
	workers = min(workers, (count+block-1)/block)

	var next atomic.Int64
	run := func() {
		for ctx.Err() == nil {
			end := int(next.Add(int64(block)))
			for i := end - block; i < min(end, count); i++ {
				work(i)
			}
			if end >= count {
				return
			}
		}
	}
	if workers <= 1 {
		run()
		return ctx.Err()
	}

	var group sync.WaitGroup
	var failure atomic.Pointer[any]
	for range workers {
		group.Go(func() {
			defer func() {
				if reason := recover(); reason != nil {
					failure.CompareAndSwap(nil, &reason)
				}
			}()
			run()
		})
	}
	group.Wait()
	if reason := failure.Load(); reason != nil {
		panic(*reason)
	}
	return ctx.Err()
}
