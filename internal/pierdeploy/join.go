package pierdeploy

import (
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/c1ayooo/4zrcin/internal/nodesync"
)

// JoinURLs builds the two addresses a node dials. hubHost is the Hub's
// host:port on the relay, apiBase the console's base URL there. With no
// relay (hubHost empty) the control plane's own endpoints are used as given.
func JoinURLs(hubEndpoint, hubToken, consoleBase, hubHost, apiBase string) (serverURL, apiURL string, err error) {
	if strings.TrimSpace(hubHost) == "" {
		u, perr := url.Parse(hubEndpoint)
		if perr != nil || u.Host == "" {
			return "", "", fmt.Errorf("Hub 地址无效 %q", hubEndpoint)
		}
		u.User = url.User(hubToken)
		return u.String(), strings.TrimRight(consoleBase, "/"), nil
	}
	u, perr := url.Parse(hubEndpoint)
	if perr != nil || u.Scheme == "" {
		return "", "", fmt.Errorf("Hub 地址无效 %q", hubEndpoint)
	}
	if _, _, perr := net.SplitHostPort(hubHost); perr != nil {
		return "", "", fmt.Errorf("Hub 发布地址无效 %q：%v", hubHost, perr)
	}
	published := &url.URL{Scheme: u.Scheme, Host: hubHost, User: url.User(hubToken)}
	if strings.TrimSpace(apiBase) == "" {
		return "", "", fmt.Errorf("控制台发布地址为空")
	}
	return published.String(), strings.TrimRight(apiBase, "/"), nil
}

// JoinFile builds the join document for one deployed node.
func JoinFile(hubEndpoint, hubToken, consoleBase, hubHost, apiBase, nodeID, nodeName, nodeToken, workspace, rulesDir string) (nodesync.JoinFile, error) {
	serverURL, apiURL, err := JoinURLs(hubEndpoint, hubToken, consoleBase, hubHost, apiBase)
	if err != nil {
		return nodesync.JoinFile{}, err
	}
	if !strings.HasPrefix(workspace, "/") {
		return nodesync.JoinFile{}, fmt.Errorf("工作目录 %q 必须是绝对路径", workspace)
	}
	if !strings.HasPrefix(rulesDir, "/") {
		return nodesync.JoinFile{}, fmt.Errorf("规则目录 %q 必须是绝对路径", rulesDir)
	}
	return nodesync.JoinFile{
		ServerURL: serverURL, APIURL: apiURL, NodeToken: nodeToken,
		NodeID: nodeID, NodeName: nodeName, Workspace: workspace, RulesDir: rulesDir,
	}, nil
}
