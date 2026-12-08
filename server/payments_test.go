package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func signedPaymentFields(t *testing.T, key *rsa.PrivateKey, fields map[string]string) url.Values {
	t.Helper()
	copyFields := make(map[string]string, len(fields)+1)
	for name, value := range fields {
		copyFields[name] = value
	}
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA1, paymentDigest(copyFields))
	if err != nil {
		t.Fatal(err)
	}
	copyFields["sign"] = base64.StdEncoding.EncodeToString(signature)
	values := make(url.Values, len(copyFields))
	for name, value := range copyFields {
		values.Set(name, value)
	}
	return values
}

func paymentRequest(t *testing.T, handler http.Handler, method, path, token string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestPaymentsValidateAndSettleExactlyOnce(t *testing.T) {
	app, handler := testApp(t)
	token := account(t, handler, "payer")
	uid := app.store.tokens[token].UID
	merchantKey, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	platformKey, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	queryStarted, notificationDone := make(chan struct{}), make(chan struct{})
	var signal sync.Once
	gatewayServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if err := request.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		fields := map[string]string{
			"retcode":  "SUCCESS",
			"reqsn":    request.Form.Get("reqsn"),
			"cusid":    "merchant",
			"appid":    "app",
			"signtype": "RSA",
		}
		switch request.URL.Path {
		case "/unitorder/nativepay":
			fields["trxstatus"] = "0000"
			fields["payinfo"] = "weixin://pay/test"
		case "/tranx/queryconfirm":
			signal.Do(func() { close(queryStarted) })
			<-notificationDone
			fields["trxstatus"] = "0000"
			fields["trxcode"] = "VSP501"
			fields["trxamt"] = "2000"
			fields["cusorderid"] = request.Form.Get("reqsn")
			fields["trxid"] = "query-receipt-" + request.Form.Get("reqsn")
		default:
			http.NotFound(w, request)
			return
		}
		if err := json.NewEncoder(w).Encode(signedPaymentJSON(t, platformKey, fields)); err != nil {
			t.Error(err)
		}
	}))
	defer gatewayServer.Close()
	var release sync.Once
	unblock := func() { release.Do(func() { close(notificationDone) }) }
	defer unblock()

	gateway := &allinpay{
		merchant: "merchant", appID: "app", notify: "https://example.com/api/payments/notify",
		gateway: gatewayServer.URL, private: merchantKey, platform: &platformKey.PublicKey,
		client: gatewayServer.Client(),
	}
	paymentMux := http.NewServeMux()
	app.registerPayments(paymentMux, gateway)

	create := call(paymentMux, "POST", "/api/payments/create", token, []byte(`{"yuan":20}`))
	if create.Code != http.StatusOK {
		t.Fatalf("create: %d %s", create.Code, create.Body)
	}
	var created struct {
		ID      string `json:"id"`
		Credits int    `json:"credits"`
	}
	if err := json.Unmarshal(create.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if len(created.ID) != 32 || created.Credits != 200 {
		t.Fatalf("unexpected order: %+v", created)
	}

	status := call(paymentMux, "GET", "/api/payments/status?id="+url.QueryEscape(created.ID), token, nil)
	if status.Code != http.StatusOK || !strings.Contains(status.Body.String(), `"paid":false`) {
		t.Fatalf("unpaid status: %d %s", status.Code, status.Body)
	}
	otherToken := account(t, handler, "otherpayer")
	if cross := call(paymentMux, "GET", "/api/payments/status?id="+url.QueryEscape(created.ID), otherToken, nil); cross.Code != http.StatusNotFound {
		t.Fatalf("cross-account order visibility: %d", cross.Code)
	}
	if cross := call(paymentMux, "POST", "/api/payments/confirm?id="+created.ID, otherToken, nil); cross.Code != http.StatusNotFound {
		t.Fatalf("cross-account confirmation: %d", cross.Code)
	}

	badSignature := signedPaymentFields(t, platformKey, map[string]string{
		"cusid": "merchant", "appid": "app", "signtype": "RSA", "trxstatus": "0000",
		"trxcode": "VSP501", "trxamt": "2000", "cusorderid": created.ID, "trxid": "bad-signature",
	})
	badSignature.Set("sign", "not-a-signature")
	if response := paymentRequest(t, paymentMux, "POST", "/api/payments/notify", "", badSignature); response.Code != http.StatusBadRequest {
		t.Fatalf("bad signature accepted: %d", response.Code)
	}

	wrongAmount := signedPaymentFields(t, platformKey, map[string]string{
		"cusid": "merchant", "appid": "app", "signtype": "RSA", "trxstatus": "0000",
		"trxcode": "VSP501", "trxamt": "5000", "cusorderid": created.ID, "trxid": "wrong-amount",
	})
	if response := paymentRequest(t, paymentMux, "POST", "/api/payments/notify", "", wrongAmount); response.Code != http.StatusConflict {
		t.Fatalf("wrong amount status: %d", response.Code)
	}

	for _, field := range []string{"cusid", "appid"} {
		fields := map[string]string{"cusid": "merchant", "appid": "app", "signtype": "RSA", "trxstatus": "0000", "trxcode": "VSP501", "trxamt": "2000", "cusorderid": created.ID, "trxid": "other-merchant"}
		fields[field] = "other"
		if response := paymentRequest(t, paymentMux, "POST", "/api/payments/notify", "", signedPaymentFields(t, platformKey, fields)); response.Code != http.StatusBadRequest {
			t.Fatalf("wrong %s accepted: %d", field, response.Code)
		}
	}
	assertCredits(t, app.store, uid, 0)
	validNotification := signedPaymentFields(t, platformKey, map[string]string{
		"cusid": "merchant", "appid": "app", "signtype": "RSA", "trxstatus": "0000",
		"trxcode": "VSP501", "trxamt": "2000", "cusorderid": created.ID, "trxid": "receipt-1",
	})
	for attempt := 0; attempt < 8; attempt++ {
		response := paymentRequest(t, paymentMux, "POST", "/api/payments/notify", "", validNotification)
		if response.Code != http.StatusOK || response.Body.String() != "success" {
			t.Fatalf("notification %d: %d %s", attempt, response.Code, response.Body)
		}
	}
	assertCredits(t, app.store, uid, 200)

	second := call(paymentMux, "POST", "/api/payments/create", token, []byte(`{"yuan":20}`))
	if second.Code != http.StatusOK {
		t.Fatalf("second create: %d %s", second.Code, second.Body)
	}
	var secondOrder struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(second.Body.Bytes(), &secondOrder); err != nil {
		t.Fatal(err)
	}
	confirmPath := "/api/payments/confirm?id=" + url.QueryEscape(secondOrder.ID)
	var wait sync.WaitGroup
	responses := make(chan int, 8)
	for attempt := 0; attempt < 8; attempt++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			responses <- call(paymentMux, "POST", confirmPath, token, nil).Code
		}()
	}
	select {
	case <-queryStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("active query was not called")
	}
	concurrentNotify := signedPaymentFields(t, platformKey, map[string]string{"cusid": "merchant", "appid": "app", "signtype": "RSA", "trxstatus": "0000", "trxcode": "VSP501", "trxamt": "2000", "cusorderid": secondOrder.ID, "trxid": "query-receipt-" + secondOrder.ID})
	if response := paymentRequest(t, paymentMux, "POST", "/api/payments/notify", "", concurrentNotify); response.Code != 200 {
		t.Errorf("concurrent notify: %d", response.Code)
	}
	unblock()
	wait.Wait()
	close(responses)
	for status := range responses {
		if status != http.StatusOK {
			t.Fatalf("concurrent confirm status: %d", status)
		}
	}
	assertCredits(t, app.store, uid, 400)
}

func signedPaymentJSON(t *testing.T, key *rsa.PrivateKey, fields map[string]string) map[string]string {
	t.Helper()
	values := signedPaymentFields(t, key, fields)
	result := make(map[string]string, len(values))
	for name, items := range values {
		result[name] = items[0]
	}
	return result
}
