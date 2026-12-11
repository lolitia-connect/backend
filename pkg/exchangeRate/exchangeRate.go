package exchangeRate

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-resty/resty/v2"
	"github.com/perfect-panel/server/pkg/logging"
	"go.uber.org/zap"
)

const (
	Url = "https://api.apilayer.com"
)

type Response struct {
	Success bool   `json:"success"`
	Terms   string `json:"terms"`
	Privacy string `json:"privacy"`
	Query   struct {
		From   string  `json:"from"`
		To     string  `json:"to"`
		Amount float64 `json:"amount"`
	} `json:"query"`
	Info struct {
		Timestamp int64   `json:"timestamp"`
		Quote     float64 `json:"quote"`
	} `json:"info"`
	Result float64 `json:"result"`
}

func GetExchangeRete(form, to, access string, amount float64) (float64, error) {
	client := resty.NewWithClient(&http.Client{Transport: http.DefaultTransport}).SetBaseURL(Url).SetRetryCount(3).SetTimeout(5 * time.Second)
	return convert(client, form, to, access, amount)
}

func convert(client *resty.Client, from, to, access string, amount float64) (float64, error) {
	amountStr := strconv.FormatFloat(amount, 'f', -1, 64)
	result := new(Response)
	resp, err := client.R().SetQueryParams(map[string]string{
		"from":   from,
		"to":     to,
		"amount": amountStr,
	}).SetHeader("apikey", access).SetResult(result).Get("/currency_data/convert")
	if err != nil {
		return 0, err
	}
	if !result.Success {
		zap.S().Debugw("exchange rate lookup rejected",
			zap.String("from", from),
			zap.String("to", to),
			zap.String("detail", logging.Clamp(resp.String())),
		)
		return 0, errors.New("exchange rate failed")
	}
	return result.Result, nil
}
