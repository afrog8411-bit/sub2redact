package handler

import (
	"net/http/httptest"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/privstats"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestPrivacySummaryUserIsolation(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/api/v1/privacy/summary?user_id=999", nil)
	PrivacySummary(c)
	require.Equal(t, 401, w.Code)
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	m.MatchExpectationsInOrder(false)
	m.ExpectExec("DELETE FROM privacy_daily_stats").WillReturnResult(sqlmock.NewResult(0, 0))
	m.ExpectQuery(`WHERE user_id=\$1`).WithArgs(int64(42), sqlmock.AnyArg(), sqlmock.AnyArg()).WillReturnRows(sqlmock.NewRows([]string{"i", "protocol", "checked", "masked", "blocked", "items", "elapsed_us"}))
	m.ExpectQuery(`WHERE user_id=\$1`).WithArgs(int64(42), sqlmock.AnyArg(), sqlmock.AnyArg()).WillReturnRows(
		sqlmock.NewRows([]string{"i", "protocol", "checked", "masked", "blocked", "items", "elapsed_us"}).
			AddRow(6, "gemini", 1, 0, 1, 0, 1000).
			AddRow(6, "images", 1, 1, 0, 1, 2000))
	stop := privstats.Start(db)
	w = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/api/v1/privacy/summary?user_id=999", nil)
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 42})
	PrivacySummary(c)
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `"protocols":[]`)
	w = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/api/v1/privacy/summary", nil)
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 42})
	PrivacySummary(c)
	stop()
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `"protocol":"images"`)
	require.Contains(t, w.Body.String(), `"protocol":"gemini"`)
	require.NoError(t, m.ExpectationsWereMet())
}
