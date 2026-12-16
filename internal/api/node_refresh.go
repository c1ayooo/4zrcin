package api

// 4z product code (no upstream counterpart): a scan node that has just
// connected (a freshly deployed one, or one that came back) is only visible
// after a Hub discovery refresh, and the cached snapshot is what checkNode
// reads. Dispatch and intent creation that name such a node used to refuse
// with "节点不存在" until someone opened the nodes list first; this helper
// gives the check one bounded discovery refresh on its failure path, so the
// refusal means what it says.

import (
	"context"
	"time"

	"github.com/c1ayooo/4zrcin/internal/executor"
)

// nodeDiscoveryBudget bounds the one refresh checkNode may spend.
const nodeDiscoveryBudget = 3 * time.Second

// nodeExistsAfterRefresh says whether the node is known, refreshing the Hub's
// discovery once when it is not. An executor without discovery, a refresh
// failure, and a still-unknown node all read as "not known": the caller's
// refusal keeps its original wording.
func (s *Server) nodeExistsAfterRefresh(id string) bool {
	if s.HasNode(id) {
		return true
	}
	discovery, ok := s.Exec.(executor.NodeDiscovery)
	if !ok {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), nodeDiscoveryBudget)
	defer cancel()
	if err := discovery.RefreshNodes(ctx); err != nil {
		return false
	}
	return s.HasNode(id)
}
