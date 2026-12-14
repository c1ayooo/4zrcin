package aop

// 4z fork-owned. The WAF outbound slowdown's turn extension (wafpolicy's
// SlowdownExtension): the wire contract lives in 4zcontrol/wafpolicy, which the
// node extension decodes with, so neither side re-declares the payload.

import (
	"log"

	"github.com/c1ayooo/4zcontrol/wafpolicy"
	"google.golang.org/protobuf/types/known/anypb"
)

// wafSlowdownExtension encodes the pacing payload for a turn slowed at
// minIntervalMS. A non-positive interval sends nothing. An encode failure of a
// one-integer struct cannot happen; if it did, the turn would run unpaced, so
// it is said out loud rather than swallowed.
func wafSlowdownExtension(minIntervalMS int) *anypb.Any {
	if minIntervalMS <= 0 {
		return nil
	}
	extension, err := wafpolicy.SlowdownExtension(minIntervalMS)
	if err != nil {
		log.Printf("aop: WAF 出站减速载荷没有带上，本轮不减速：%v", err)
		return nil
	}
	return extension
}
