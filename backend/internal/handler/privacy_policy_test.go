package handler

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/privstats"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestPrivacyPolicyHandlers(t *testing.T) {
	request := func(method, body string, authenticated bool) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(method, "/api/v1/privacy/policies?user_id=77", strings.NewReader(body))
		if authenticated {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 42})
		}
		if method == "GET" {
			PrivacyPolicies(c)
		} else {
			c.Params = gin.Params{{Key: "id", Value: "5"}}
			UpdatePrivacyPolicy(c)
		}
		return w
	}
	const standard = `{"mode":"standard","version":0}`
	require.Equal(t, 401, request("GET", "", false).Code)
	require.Equal(t, 401, request("PUT", standard, false).Code)
	for _, body := range []string{`{"mode":"off","version":0}`, `{"mode":"standard"}`, `{"mode":"standard","version":-1}`, `{"mode":"standard","version":null}`, `{"mode":"standard","version":0.5}`, `{"mode":"standard","version":0,"user_id":77}`, `{"mode":"standard","version":0,"image_ocr":null}`, `{"mode":"standard","version":0,"image_ocr":"true"}`, standard + standard} {
		require.Equal(t, 400, request("PUT", body, true).Code, body)
	}
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	m.MatchExpectationsInOrder(false)
	m.ExpectExec("DELETE FROM privacy_daily_stats").WillReturnResult(sqlmock.NewResult(0, 0))
	stop := privstats.Start(db)
	defer stop()
	privstats.SetEnhancedAvailable(false)
	require.Equal(t, 503, request("PUT", `{"mode":"enhanced","version":0}`, true).Code)
	m.ExpectQuery(`SELECT k.id,k.name,`).WithArgs(int64(42)).WillReturnRows(sqlmock.NewRows([]string{"id", "name", "mode", "version", "image_ocr"}).AddRow(5, "demo", "standard", 0, false))
	w := request("GET", "", true)
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `"keys":[{"id":5,"name":"demo","mode":"standard","version":0,"image_ocr":false}]`)
	require.Contains(t, w.Body.String(), `"enhanced_available":false`)
	require.Contains(t, w.Body.String(), `"image_ocr_available":false`)
	const on = `{"mode":"standard","version":0,"image_ocr":true}`
	require.Equal(t, 503, request("PUT", on, true).Code)
	privstats.SetImageOCRAvailable(true)
	defer privstats.SetImageOCRAvailable(false)
	m.ExpectQuery("WITH owned AS").WithArgs(int64(42), int64(5), "standard", int64(0), true).WillReturnRows(sqlmock.NewRows([]string{"name", "version", "image_ocr"}).AddRow("demo", 1, true))
	w = request("PUT", on, true)
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `"image_ocr":true`)
	for _, status := range []int{404, 409, 200} {
		rows := sqlmock.NewRows([]string{"name", "version", "image_ocr"})
		if status == 409 {
			rows.AddRow("demo", nil, false)
		} else if status == 200 {
			rows.AddRow("demo", 1, false)
		}
		m.ExpectQuery(`WITH owned AS`).WithArgs(int64(42), int64(5), "standard", int64(0), nil).WillReturnRows(rows)
		w = request("PUT", standard, true)
		require.Equal(t, status, w.Code)
		if status == 200 {
			require.Contains(t, w.Body.String(), `"version":1`)
		}
	}
	stop()
	require.NoError(t, m.ExpectationsWereMet())
}
