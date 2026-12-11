package xmirror

import (
	"net/http"

	"github.com/elythia-network/elythia/plugin"
)

// Role policy keys. 既定値と値の範囲は本体の internal/effectivepolicy にあり、
// ロールの編集画面から変える。
const (
	policyTimeline          = "canUseXMirrorTimeline"
	policyPost              = "canViewXMirrorPost"
	policyProfile           = "canViewXMirrorProfile"
	policySubscribe         = "canSubscribeXMirror"
	policySubscriptionLimit = "xMirrorSubscriptionLimit"
	maxSubscriptionLimit    = 1000
)

// viewerPolicy is what the viewer's roles allow in x-mirror.
type viewerPolicy struct {
	Timeline          bool `json:"timeline"`
	Post              bool `json:"post"`
	Profile           bool `json:"profile"`
	Subscribe         bool `json:"subscribe"`
	SubscriptionLimit int  `json:"subscriptionLimit"`
}

var errPolicyUnavailable = plugin.NewCodedStatusError(http.StatusInternalServerError, "x-mirror policy resolution failed", "POLICY_UNAVAILABLE")

// readPolicy resolves the viewer's x-mirror policies through the host.
//
// **解決できなければ断る。** 既定値で通すと、ロールで止めた利用者が、ポリシーの
// 解決に失敗した間だけ使えてしまう(fxtwitter-preview と同じ方針)。
func readPolicy(req plugin.Request) (viewerPolicy, error) {
	policyReq, ok := req.(plugin.CheckedRolePolicyRequest)
	if !ok || req.UserID() == "" {
		return viewerPolicy{}, errPolicyUnavailable
	}
	values, err := policyReq.CheckedRolePolicies(policyTimeline, policyPost, policyProfile, policySubscribe, policySubscriptionLimit)
	if err != nil {
		return viewerPolicy{}, errPolicyUnavailable
	}
	var p viewerPolicy
	var oks [5]bool
	p.Timeline, oks[0] = values[policyTimeline].(bool)
	p.Post, oks[1] = values[policyPost].(bool)
	p.Profile, oks[2] = values[policyProfile].(bool)
	p.Subscribe, oks[3] = values[policySubscribe].(bool)
	p.SubscriptionLimit, oks[4] = values[policySubscriptionLimit].(int)
	for _, ok := range oks {
		if !ok {
			return viewerPolicy{}, errPolicyUnavailable
		}
	}
	if p.SubscriptionLimit < 0 || p.SubscriptionLimit > maxSubscriptionLimit {
		return viewerPolicy{}, errPolicyUnavailable
	}
	return p, nil
}

func forbiddenByPolicy(what string) error {
	return plugin.NewCodedStatusError(http.StatusForbidden, what+" is not allowed for your role", "NOT_ALLOWED_BY_ROLE")
}

// allow checks login and one policy. モデレーターも同じくロールで決める
// (止められたモデレーターが自分の閲覧まで止めたいことがあるため、ここで例外にしない)。
// 管理用のルートは requireModerator で守り、ここは通さない。
func allow(req plugin.Request, pick func(viewerPolicy) bool, what string) (viewerPolicy, error) {
	if err := requireUser(req); err != nil {
		return viewerPolicy{}, err
	}
	p, err := readPolicy(req)
	if err != nil {
		return viewerPolicy{}, err
	}
	if !pick(p) {
		return p, forbiddenByPolicy(what)
	}
	return p, nil
}

var (
	canTimeline  = func(p viewerPolicy) bool { return p.Timeline }
	canPost      = func(p viewerPolicy) bool { return p.Post }
	canProfile   = func(p viewerPolicy) bool { return p.Profile }
	canSubscribe = func(p viewerPolicy) bool { return p.Subscribe }
	// 何か1つでも使えれば通す(リアクションやメディアは、タイムライン・詳細・
	// プロフィールのどこからでも触るため)。
	canAny = func(p viewerPolicy) bool { return p.Timeline || p.Post || p.Profile }
)
