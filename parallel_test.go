package solarpv

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// series of made-up weather, one value every ten minutes.
func madeUpWeather(count int) []Weather {
	start := time.Date(2027, 3, 1, 0, 5, 0, 0, time.UTC)
	weather := make([]Weather, count)
	for i := range weather {
		moment := start.Add(time.Duration(i) * 10 * time.Minute)
		weather[i] = Weather{Time: moment, Air: float64(i%40) - 5, Wind: float64(i % 11)}
		sun := SunAt(moment, Place{52.23, 21.01, 110}, Air{})
		if sun.Zenith < 88 {
			weather[i].Light = SplitGlobal(900*cosd(sun.Zenith)*float64(1+i%5)/5, sun.Zenith, Extraterrestrial(moment))
		}
	}
	return weather
}

// Run with the race detector: go test -race.
func TestManyGoroutinesShareOneSystem(t *testing.T) {
	weather := madeUpWeather(600)
	tracker, rows := fields()
	rows.Arrays[0].Horizon = Horizon{{90, 5}, {270, 12}}
	for number, system := range append(append(chainSystems(), roof(t), pvsystRoof(t), tracker, rows, sandiaRoofs(t), shadedRoof(t), fieldOfTrackers()), doubleSided()...) {
		want, err := system.Run(weather)
		if err != nil {
			t.Fatal(err)
		}
		var group sync.WaitGroup
		for i := range 32 {
			group.Go(func() {
				got, err := system.RunParallel(t.Context(), weather, i%4) // some of them start workers too
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Errorf("system %d, goroutine %d: another result, error %v", number, i, err)
				}
			})
		}
		group.Wait()
	}
}

func TestParallelGivesTheSameResults(t *testing.T) {
	system := chainSystems()[1]
	for _, count := range []int{0, 1, blockSize - 1, blockSize, blockSize + 1, 5*blockSize + 7} {
		weather := madeUpWeather(count)
		want, err := system.Run(weather)
		if err != nil || len(want) != count {
			t.Fatalf("%d moments: %d results, %v", count, len(want), err)
		}
		for _, workers := range []int{-1, 0, 1, 2, 7, 1000} {
			got, err := system.RunParallel(t.Context(), weather, workers)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("%d moments with %d workers: another result, error %v", count, workers, err)
			}
		}
	}
}

func TestParallelDoesEachOnce(t *testing.T) {
	const count = 10*blockSize + 3
	var done [count]atomic.Int32
	if err := parallel(t.Context(), count, 8, func(i int) { done[i].Add(1) }); err != nil {
		t.Fatal(err)
	}
	for i := range done {
		if n := done[i].Load(); n != 1 {
			t.Fatalf("%d was done %d times", i, n)
		}
	}
}

func TestParallelStopsWithItsContext(t *testing.T) {
	for _, workers := range []int{1, 4} {
		ctx, cancel := context.WithCancel(t.Context())
		var done atomic.Int64
		err := parallel(ctx, 1000*blockSize, workers, func(int) {
			if done.Add(1) == blockSize {
				cancel()
			}
		})
		if !errors.Is(err, context.Canceled) || done.Load() > int64(100*blockSize) {
			t.Errorf("%d workers: error %v after %d of %d", workers, err, done.Load(), 1000*blockSize)
		}
		if out, err := chainSystems()[0].RunParallel(ctx, madeUpWeather(300), workers); out != nil || !errors.Is(err, context.Canceled) {
			t.Errorf("%d workers: %d results of a cancelled run, error %v", workers, len(out), err)
		}
	}
}

type brokenCover struct{}

func (brokenCover) Transmits(float64) float64 { panic("broken cover") }

// A panic in a goroutine would end the whole program of the caller.
func TestCallerCanRecoverFromPanic(t *testing.T) {
	system := chainSystems()[0]
	system.Arrays[0].Cover = brokenCover{}
	for _, workers := range []int{1, 4} {
		func() {
			defer func() {
				if reason := recover(); fmt.Sprint(reason) != "broken cover" {
					t.Errorf("%d workers: recovered %v", workers, reason)
				}
			}()
			_, err := system.RunParallel(t.Context(), madeUpWeather(1000), workers)
			t.Errorf("%d workers: no panic, error %v", workers, err)
		}()
	}
}

func BenchmarkYearHourly(b *testing.B) {
	system, weather := chainSystems()[0], madeUpWeather(8760)
	for _, workers := range []int{1, 2, 4, 8, 0} {
		b.Run(fmt.Sprintf("workers=%d", workers), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := system.RunParallel(b.Context(), weather, workers); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
