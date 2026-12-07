package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// The handler now resolves previous_response_id through the upstream scheduler
// before applying the local prepared-session identity. Exercise that combination
// rather than selecting the continuation through the pool's shortcut.
func TestOpenAISessionPoolContinuationThroughResponseOwnerScheduler(t *testing.T) {
	for _, advanced := range []bool{false, true} {
		for _, composite := range []bool{false, true} {
			t.Run(fmt.Sprintf("advanced=%v/composite=%v", advanced, composite), func(t *testing.T) {
				svc, _ := newOpenAIWSLatencyTestService(t)
				previous, _ := openAIAdvancedSchedulerSettingCache.Load().(*cachedOpenAIAdvancedSchedulerSetting)
				t.Cleanup(func() { openAIAdvancedSchedulerSettingCache.Store(previous) })
				openAIAdvancedSchedulerSettingCache.Store(&cachedOpenAIAdvancedSchedulerSetting{
					enabled: advanced, stickyWeightedEnabled: advanced,
					expiresAt: time.Now().Add(time.Hour).UnixNano(),
				})
				owner := preparedTestAccount(11, 1)
				owner.Priority = 100
				svc.accountRepo = schedulerTestOpenAIAccountRepo{accounts: []Account{owner}}
				seedPreparedPool(t, svc, owner, 2)
				ctx := context.Background()
				if composite {
					ctx = WithCompositeCandidatePlatforms(ctx, []string{PlatformOpenAI, PlatformDeepseek})
				}
				first := preparedHTTPSession(svc, 1, "upgrade-continuation")
				retry, err := first.PrepareHTTP(ctx, []byte(`{"input":"hello"}`))
				require.NoError(t, err)
				require.False(t, retry)
				selected, _, err := first.SelectTarget(ctx, nil, OpenAIUpstreamTransportHTTPSSE)
				require.NoError(t, err)
				require.NotNil(t, selected)
				if selected.ReleaseFunc != nil {
					defer selected.ReleaseFunc()
				}
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
				require.NoError(t, first.ApplyUpstreamSessionIdentity(ctx, c, selected.Account, "gpt-5.1"))
				identity := OpenAIWSLatencyUpstreamSessionID(c)
				require.Equal(t, "prepared-11-0", identity)
				first.Observe(ctx, 1, selected.Account, &OpenAIForwardResult{}, nil)
				require.NoError(t, svc.getOpenAIWSStateStore().BindResponseAccount(ctx, 1, "resp-upgrade-owner", owner.ID, time.Hour))

				// A more attractive account appears before the continuation. The
				// response owner must still win, including in sticky-weighted mode.
				peer := preparedTestAccount(22, 1)
				svc.accountRepo = schedulerTestOpenAIAccountRepo{accounts: []Account{peer, owner}}
				next := preparedHTTPSession(svc, 1, "upgrade-continuation")
				retry, err = next.PrepareHTTP(ctx, []byte(`{"input":"next","previous_response_id":"resp-upgrade-owner"}`))
				require.NoError(t, err)
				require.False(t, retry)
				selected, decision, err := svc.SelectAccountWithSchedulerForCapability(ctx, next.groupID,
					"resp-upgrade-owner", next.sessionHash, "gpt-5.1", nil,
					OpenAIUpstreamTransportAny, OpenAIEndpointCapabilityResponses, false, false, true)
				require.NoError(t, err)
				require.NotNil(t, selected)
				if selected.ReleaseFunc != nil {
					defer selected.ReleaseFunc()
				}
				require.True(t, decision.StickyPreviousHit)
				require.Equal(t, owner.ID, selected.Account.ID)
				require.NoError(t, next.ApplyUpstreamSessionIdentity(ctx, c, selected.Account, "gpt-5.1"))
				require.Equal(t, identity, OpenAIWSLatencyUpstreamSessionID(c))
				require.Len(t, svc.getOpenAIWSLatencyCandidatePool(ctx, openAISessionPoolKey).Candidates, 1)
			})
		}
	}
}

func TestOpenAISessionPoolSelectionRespectsCompositeCandidateRestrictions(t *testing.T) {
	for _, denied := range []bool{false, true} {
		t.Run(fmt.Sprintf("denied=%v", denied), func(t *testing.T) {
			svc, _ := newOpenAIWSLatencyTestService(t)
			account := preparedTestAccount(11, 1)
			svc.accountRepo = schedulerTestOpenAIAccountRepo{accounts: []Account{account}}
			seedPreparedPool(t, svc, account, 1)
			ctx := context.Background()
			session := preparedHTTPSession(svc, 1, "upgrade-candidate-mask")
			retry, err := session.PrepareHTTP(ctx, []byte(`{"input":"hello"}`))
			require.NoError(t, err)
			require.False(t, retry)
			require.Equal(t, account.ID, session.state(ctx).TargetID)
			selectionCtx := WithCompositeCandidatePlatforms(ctx, []string{PlatformDeepseek})
			if denied {
				selectionCtx = WithCompositeCandidatePlatforms(ctx, []string{PlatformOpenAI, PlatformDeepseek})
				selectionCtx = WithCompositePoolDeniedPlatforms(selectionCtx, []string{PlatformOpenAI})
			}
			selected, _, err := session.SelectTarget(selectionCtx, nil, OpenAIUpstreamTransportHTTPSSE)
			require.NoError(t, err)
			require.Nil(t, selected, "prepared sessions must obey the same per-attempt candidate restrictions")
			require.Zero(t, session.state(ctx).TargetID)
			pool := svc.getOpenAIWSLatencyCandidatePool(ctx, openAISessionPoolKey)
			require.Len(t, pool.Candidates, 1, "an unsent candidate can be returned for another request")
			require.Empty(t, pool.Candidates[0].LeaseID)
			require.False(t, pool.Candidates[0].Committed)
		})
	}
}
