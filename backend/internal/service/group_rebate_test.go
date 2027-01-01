//go:build unit

package service

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestGroupRebateInput(t *testing.T) {
	start := time.Now().Add(time.Hour)
	in := GroupRebateInput{GroupID: 1, StartsAt: &start, EndsAt: start.Add(time.Hour)}
	for _, rate := range []float64{0, -1, 0.009, 1.235, 100.01, math.NaN(), math.Inf(1)} {
		in.Percent = rate
		require.Error(t, in.validate())
	}
	for _, rate := range []float64{0.01, 2.55, 10, 100} {
		in.Percent = rate
		require.NoError(t, in.validate())
	}
	in.EndsAt = start
	require.Error(t, in.validate())
	in.StartsAt = nil
	require.NoError(t, in.validate())
	in.GroupID = 0
	require.Error(t, in.validate())
}
