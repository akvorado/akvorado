// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package core

import (
	"testing"

	"akvorado/common/helpers"
	"akvorado/outlet/kafkainput"
)

func TestWorkerRequestScale(t *testing.T) {
	ch := make(chan kafkainput.ScaleRequest, 1)
	w := worker{scaleRequestChan: ch}

	// The second request does not fit and should not block.
	w.requestScale(kafkainput.ScaleIncrease)
	w.requestScale(kafkainput.ScaleDecrease)
	if diff := helpers.Diff(len(ch), 1); diff != "" {
		t.Fatalf("requestScale() queued requests (-got, +want):\n%s", diff)
	}
	if diff := helpers.Diff(<-ch, kafkainput.ScaleIncrease); diff != "" {
		t.Fatalf("requestScale() (-got, +want):\n%s", diff)
	}
}
