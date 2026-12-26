package service

import (
	"errors"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ciliverse/cilikube/internal/models"
	"github.com/ciliverse/cilikube/internal/store"
	"github.com/stretchr/testify/require"
)

func identityAccount(t *testing.T) (*AuthService, *store.User, *models.LoginRequest) {
	t.Helper()
	s, st := setupTestAuthService()
	login := &models.LoginRequest{Username: "account", Password: "First-pass1!"}
	user := &store.User{Username: login.Username, PasswordHash: login.Password, Email: "account@example.org", IsActive: true}
	require.NoError(t, st.CreateUser(user))
	current, err := st.GetUserByID(user.ID)
	require.NoError(t, err)
	return s, current, login
}

func TestIdentityPasswordAndStatusRevokeSessions(t *testing.T) {
	s, user, login := identityAccount(t)
	signIn := func() string {
		resp, err := s.Login(login, "", "")
		require.NoError(t, err)
		require.NotEmpty(t, resp.Token)
		sessions := s.securityService.GetUserSessions(user.ID)
		require.Len(t, sessions, 1)
		return sessions[0].SessionID
	}
	first := signIn()
	require.NoError(t, s.ChangePassword(user.ID, &models.ChangePasswordRequest{
		OldPassword: login.Password, NewPassword: "Changed-pass2!",
	}))
	require.Error(t, s.securityService.ValidateSessionID(first))
	_, err := s.Login(login, "", "")
	require.Error(t, err)
	// A second password request that read the old hash before the change
	// cannot create a session after the revocation completed.
	_, err = s.finishLogin(user, "", "", "password")
	require.Error(t, err)
	login.Password = "Changed-pass2!"
	second := signIn()
	require.NoError(t, s.UpdateUserStatus(user.ID, false))
	require.Error(t, s.securityService.ValidateSessionID(second))
	require.NoError(t, s.UpdateUserStatus(user.ID, true))
	third := signIn()
	require.NoError(t, s.DeleteUser(user.ID))
	require.Error(t, s.securityService.ValidateSessionID(third))
	rows, _, err := s.store.ListAuditLogs(0, 100)
	require.NoError(t, err)
	count := 0
	for _, row := range rows {
		if row.Action == "login" {
			count++
		}
		if row.Resource == "session" {
			require.Empty(t, row.ResourceID)
		}
		require.NotContains(t, row.Details, "sess_")
		require.NotContains(t, row.Details, login.Password)
	}
	require.Equal(t, 3, count)
}

func TestIdentityEnrollmentAndChallengeAreScoped(t *testing.T) {
	s, user, login := identityAccount(t)
	_, err := s.Login(login, "", "")
	require.NoError(t, err)
	session := s.securityService.GetUserSessions(user.ID)[0].SessionID
	secret, uri, err := s.BeginTOTPSetup(user.ID, session)
	require.NoError(t, err)
	parsed, err := url.Parse(uri)
	require.NoError(t, err)
	require.NotEmpty(t, secret)
	require.Equal(t, secret, parsed.Query().Get("secret"))
	got, err := s.store.GetUserByUsername(user.Username)
	require.NoError(t, err)
	require.Empty(t, got.TOTPSecret)
	require.False(t, got.TOTPEnabled)
	require.ErrorContains(t, s.ConfirmTOTP(user.ID, "different", "invalid"), "expired")
	require.ErrorContains(t, s.ConfirmTOTP(user.ID, session, "invalid"), "invalid")
	user.DisplayName = "updated"
	require.NoError(t, s.store.UpdateUser(user))
	require.ErrorContains(t, s.ConfirmTOTP(user.ID, session, "invalid"), "expired")
	user.TOTPEnabled, user.TOTPSecret = true, secret
	require.NoError(t, s.store.UpdateTOTP(user))
	_, _, err = s.BeginTOTPSetup(user.ID, session)
	require.Error(t, err)
	profile, err := s.GetProfile(user.ID)
	require.NoError(t, err)
	require.True(t, profile.TOTPEnabled)
	start := func() string {
		result, err := s.Login(login, "", "")
		require.NoError(t, err)
		require.True(t, result.MFARequired)
		require.NotEmpty(t, result.MFAToken)
		require.Empty(t, result.Token)
		return result.MFAToken
	}
	first := start()
	other := NewAuthService(s.store, s.config)
	_, err = other.VerifyMFA(first, "invalid", "", "")
	require.ErrorContains(t, err, "expired")
	_, err = s.VerifyMFA(first, "invalid", "", "")
	require.ErrorContains(t, err, "invalid")
	_, err = s.VerifyMFA(first, "invalid", "", "")
	require.ErrorContains(t, err, "expired")
	second := start()
	require.NoError(t, s.ResetUserMFA(user.ID))
	require.Error(t, s.securityService.ValidateSessionID(session))
	_, err = s.VerifyMFA(second, "invalid", "", "")
	require.ErrorContains(t, err, "expired")
	after, err := s.store.GetUserByID(user.ID)
	require.NoError(t, err)
	require.False(t, after.TOTPEnabled)
	require.Empty(t, after.TOTPSecret)
	logs, _, err := s.store.GetAuditLogsByUserID(user.ID, 0, 100)
	require.NoError(t, err)
	counts := map[string]int{}
	for _, row := range logs {
		counts[row.Action]++
		require.NotContains(t, row.Details, secret)
		require.NotContains(t, row.Details, first)
		require.NotContains(t, row.Details, second)
	}
	require.Equal(t, 1, counts["login"])
	require.Equal(t, 1, counts["login_failed"])
}

func TestPendingChallengeExpiryAndReplacement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var challenges challengeStore[string]
		require.NoError(t, challenges.put("setup", "first"))
		require.NoError(t, challenges.put("login", "unused"))
		time.Sleep(time.Minute)
		require.NoError(t, challenges.put("setup", "second"))
		time.Sleep(4 * time.Minute)
		synctest.Wait()
		require.Len(t, challenges.items, 1)
		_, ok := challenges.consume("login", nil)
		require.False(t, ok)
		_, ok = challenges.consume("setup", func(string) bool { return true })
		require.False(t, ok)
		value, ok := challenges.consume("setup", nil)
		require.True(t, ok)
		require.Equal(t, "second", value)
		require.Empty(t, challenges.items)
	})
}

func TestPendingChallengeHasOneWinner(t *testing.T) {
	var challenges challengeStore[string]
	require.NoError(t, challenges.put("login", "value"))
	var winners atomic.Int32
	var workers sync.WaitGroup
	for range 16 {
		workers.Go(func() {
			if _, ok := challenges.consume("login", nil); ok {
				winners.Add(1)
			}
		})
	}
	workers.Wait()
	require.EqualValues(t, 1, winners.Load())
}

func TestPasskeyOriginsAndRegistrationSession(t *testing.T) {
	s, user, _ := identityAccount(t)
	s.config.WebAuthn.RPID = "example.org"
	origin := "https://app.example.org"
	other := "https://other.example.org"
	s.config.WebAuthn.Origins = []string{origin, other}
	for _, rejected := range []string{"", "null", "https://unlisted.example.org", origin + "/path"} {
		_, _, err := s.BeginPasskeyLogin(rejected)
		require.Error(t, err)
	}
	start, _, err := s.BeginPasskeyLogin(origin)
	require.NoError(t, err)
	req := httptest.NewRequest("POST", "/", nil)
	req.Header.Set("Origin", other)
	_, err = s.FinishPasskeyLogin(start, req, "", "")
	require.ErrorContains(t, err, "expired")
	req.Header.Set("Origin", origin)
	reg, _, err := s.BeginPasskeyRegister(user.ID, origin, "current-session")
	require.NoError(t, err)
	require.ErrorContains(t, s.FinishPasskeyRegister(user.ID, reg, "different-session", req), "expired")
	require.ErrorContains(t, s.FinishPasskeyRegister(user.ID, reg, "current-session", req), "expired")
}

type unavailableSessionStore struct{ store.Store }

func (unavailableSessionStore) DeleteUserSessions(uint) error {
	return errors.New("storage unavailable")
}

func TestLogoutReportsRevocationFailure(t *testing.T) {
	s, st := setupTestAuthService()
	s = NewAuthService(unavailableSessionStore{Store: st}, s.config)
	require.Error(t, s.Logout(1, "", ""))
	events, _, err := st.GetAuditLogsByAction("logout", 0, 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	require.Contains(t, events[0].Details, `"result":"failure"`)
	require.NotContains(t, events[0].Details, "storage unavailable")
}
