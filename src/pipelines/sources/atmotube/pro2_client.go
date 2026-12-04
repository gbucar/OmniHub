package atmotube

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	pro2PageSize       = 1440
	pro2MaxPages       = 64 // A full six-day, minute-resolution window normally takes six pages.
	pro2MaxPageBytes   = 4 << 20
	pro2MaxCursorBytes = 4096
	pro2RequestTimeout = 30 * time.Second
)

type pro2Measurement struct {
	Date             time.Time `json:"date"`
	Altitude         *int64    `json:"altitude"`
	AQS              *int64    `json:"aqs"`
	Battery          *int64    `json:"battery"`
	Charging         *bool     `json:"charging"`
	CO2              *int64    `json:"co2"`
	Humidity         *float64  `json:"h"`
	Lat              *float64  `json:"lat"`
	Lon              *float64  `json:"lon"`
	Motion           *bool     `json:"motion"`
	NOxIndex         *int64    `json:"nox_index"`
	Pressure         *float64  `json:"p"`
	PM05Num          *int64    `json:"pm05_num"`
	PM1              *float64  `json:"pm1"`
	PM10             *float64  `json:"pm10"`
	PM10Num          *int64    `json:"pm10_num"`
	PM1Num           *int64    `json:"pm1_num"`
	PM25             *float64  `json:"pm25"`
	PM25Num          *int64    `json:"pm25_num"`
	PMSize           *float64  `json:"pm_size"`
	PositionError    *int64    `json:"position_error"`
	RecentlyCharged  *bool     `json:"recently_charged"`
	SatellitesFixed  *int64    `json:"satellites_fixed"`
	SatellitesInView *int64    `json:"satellites_in_view"`
	SNR0To19         *int64    `json:"snr0_19"`
	SNR20To49        *int64    `json:"snr20_49"`
	SNR50To99        *int64    `json:"snr50_99"`
	SNRAvg           *int64    `json:"snr_avg"`
	Temperature      *float64  `json:"t"`
	VOC              *float64  `json:"voc"`
	VOCIndex         *int64    `json:"voc_index"`
}

type pro2Page struct {
	Items      []pro2Measurement
	NextCursor *string
}

func canonicalPRO2MAC(value string) (string, error) {
	value = strings.TrimSpace(value)
	if len(value) != 12 {
		// Sensor properties may store a colon-separated MAC, but the API requires 12 hex digits.
		mac, err := net.ParseMAC(value)
		if err != nil || len(mac) != 6 {
			return "", errors.New("invalid PRO 2 MAC address")
		}
		return hex.EncodeToString(mac), nil
	}
	mac, err := hex.DecodeString(value)
	if err != nil {
		return "", errors.New("invalid PRO 2 MAC address")
	}
	return hex.EncodeToString(mac), nil
}

// walkPRO2Pages delivers one page at a time; the consumer should not retain pages.
func walkPRO2Pages(ctx context.Context, client *http.Client, mac, key string, start, end time.Time, consume func([]pro2Measurement) error) error {
	if strings.TrimSpace(key) == "" {
		return nil
	}
	mac, err := canonicalPRO2MAC(mac)
	if err != nil {
		return err
	}
	if start.IsZero() || !end.After(start) {
		return errors.New("invalid PRO 2 measurement time window")
	}

	// Don't change the shared legacy client or forward the custom credential header.
	pro2Client := *client
	pro2Client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if pro2Client.Timeout <= 0 || pro2Client.Timeout > pro2RequestTimeout {
		pro2Client.Timeout = pro2RequestTimeout
	}
	endpoint := url.URL{Scheme: "https", Host: "api2.atmotube.com", Path: "/api/v1/measurements"}
	query := url.Values{
		"mac":        {mac},
		"order":      {"ASC"},
		"limit":      {strconv.Itoa(pro2PageSize)},
		"start_date": {start.Format(time.RFC3339)},
		"end_date":   {end.Format(time.RFC3339)},
	}
	seen := make(map[string]struct{})
	for range pro2MaxPages {
		endpoint.RawQuery = query.Encode()
		page, err := fetchPRO2Page(ctx, &pro2Client, endpoint.String(), key)
		if err != nil {
			return err
		}
		if page.NextCursor != nil {
			cursor := *page.NextCursor
			if len(cursor) > pro2MaxCursorBytes {
				return errors.New("PRO 2 cursor exceeds size limit")
			}
			if _, ok := seen[cursor]; ok {
				return errors.New("repeated PRO 2 cursor")
			}
			seen[cursor] = struct{}{}
			query.Set("cursor", cursor)
		}
		if err := consume(page.Items); err != nil {
			return err
		}
		if page.NextCursor == nil {
			return nil
		}
	}
	return errors.New("PRO 2 pagination exceeded page limit")
}

func fetchPRO2Page(ctx context.Context, client *http.Client, endpoint, key string) (pro2Page, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return pro2Page{}, errors.New("could not build PRO 2 request")
	}
	req.Header.Set("X-Api-Key", key)
	res, err := client.Do(req)
	if err != nil {
		return pro2Page{}, safePRO2HTTPError("request failed", err)
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return pro2Page{}, fmt.Errorf("PRO 2 request returned HTTP %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, pro2MaxPageBytes+1))
	if err != nil {
		return pro2Page{}, safePRO2HTTPError("could not read response", err)
	}
	if len(body) > pro2MaxPageBytes {
		return pro2Page{}, errors.New("PRO 2 response exceeds size limit")
	}
	var envelope struct {
		Items      json.RawMessage `json:"items"`
		NextCursor *string         `json:"next_cursor"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return pro2Page{}, errors.New("invalid PRO 2 measurement page")
	}
	// Check the count while decoding so a byte-bounded body full of tiny items
	// cannot allocate an oversized slice of measurement structs.
	items := json.NewDecoder(bytes.NewReader(envelope.Items))
	if token, err := items.Token(); err != nil || token != json.Delim('[') {
		return pro2Page{}, errors.New("invalid PRO 2 measurement page")
	}
	page := pro2Page{NextCursor: envelope.NextCursor}
	for items.More() {
		var measurement pro2Measurement
		if len(page.Items) == pro2PageSize || items.Decode(&measurement) != nil {
			return pro2Page{}, errors.New("invalid PRO 2 measurement page")
		}
		if measurement.Date.IsZero() {
			return pro2Page{}, errors.New("PRO 2 measurement is missing a date")
		}
		page.Items = append(page.Items, measurement)
	}
	return page, nil
}

func safePRO2HTTPError(operation string, err error) error {
	var timeout net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		return errors.New("PRO 2 request timed out")
	case errors.Is(err, context.Canceled):
		return errors.New("PRO 2 request canceled")
	default:
		// Transport errors can include the URL (including its opaque cursor) or response content.
		return fmt.Errorf("PRO 2 %s", operation)
	}
}
