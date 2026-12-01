// Package batch bounds parallel memory use and preserves deterministic reduction order.
package batch

import (
	"context"
	"sync"
)

func Ordered[I, O any](ctx context.Context, inputs []I, workers int, work func(I) (O, error), reduce func(int, I, O)) error {
	workers = max(1, workers)
	for i := 0; i < len(inputs); i += workers {
		if err := ctx.Err(); err != nil {
			return err
		}
		chunk := inputs[i:min(i+workers, len(inputs))]
		out := make([]O, len(chunk))
		errs := make([]error, len(chunk))
		var wg sync.WaitGroup
		for n, in := range chunk {
			wg.Add(1)
			go func() { defer wg.Done(); out[n], errs[n] = work(in) }()
		}
		wg.Wait()
		for n, in := range chunk {
			if errs[n] != nil {
				return errs[n]
			}
			reduce(i+n, in, out[n])
		}
	}
	return ctx.Err()
}
