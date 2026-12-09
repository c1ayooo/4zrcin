package aop

// The WafSlowdown payload contract lives in aop/payloads.
import (
	"github.com/chainreactors/cyber/aop/payloads"
	"google.golang.org/protobuf/types/known/anypb"
)

const WafSlowdownExtensionURL = payloads.WafSlowdownExtensionURL

func WafSlowdownExtension(minIntervalMS int) *anypb.Any {
	return payloads.WafSlowdownExtension(payloads.WafSlowdownPayload{MinIntervalMS: minIntervalMS})
}
