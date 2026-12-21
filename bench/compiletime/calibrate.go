package main

import (
	"errors"
	"math"
	"time"
)

// referenceCalibration is the calibration time on the reference machine
// (Apple M5, Go 1.27.1, measured 2026-12-16: 173 to 180 ms over five reports).
// Measure it again when calibrationStep or the reference machine changes.
const referenceCalibration = 173 * time.Millisecond

const (
	calBufLen = 1 << 16 // 512 KiB of uint64
	calRounds = 800
	calRuns   = 5
)

var calibrationSink uint64

func calibrationStep(buf []uint64) uint64 {
	var x uint64 = 0x9e3779b97f4a7c15
	for i := range buf {
		x ^= x << 13
		x ^= x >> 7
		x ^= x << 17
		buf[i] = x
	}
	const mask = calBufLen - 1
	var acc uint64
	for r := 0; r < calRounds; r++ {
		idx := uint64(r*1315423911) & mask
		for i := 0; i < calBufLen; i++ {
			v := buf[idx]
			x = x*6364136223846793005 + v + 1442695040888963407
			buf[i] = x ^ (v >> 3)
			idx = (x >> 11) & mask
			acc += x
		}
	}
	return acc
}

func measureCalibration() (time.Duration, error) {
	buf := make([]uint64, calBufLen)
	s, err := measureDurations(calRuns, func(_ int) (time.Duration, error) {
		start := time.Now()
		calibrationSink = calibrationStep(buf)
		return time.Since(start), nil
	})
	return time.Duration(math.Round(s.med)), err
}

func runnerFactor(cal, ref time.Duration) (float64, error) {
	if ref <= 0 {
		return 0, errors.New("calibration reference time is not set (referenceCalibration == 0)")
	}
	if cal <= 0 {
		return 0, errors.New("calibration time must be positive")
	}
	return float64(cal) / float64(ref), nil
}

// scaleTarget returns the scaled target in nanoseconds for display and JSON.
// Pass/miss decisions use exact integer arithmetic in judgeDuration.
func scaleTarget(target time.Duration, factor float64) float64 {
	if target == 0 {
		return 0
	}
	return float64(target) * factor
}
