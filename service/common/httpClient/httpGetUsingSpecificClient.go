package httpClient

import (
	"context"
	"fmt"
	"net/http"

	"github.com/v2rayA/v2rayA/conf"
)

func HttpGetUsingSpecificClient(c *http.Client, url string) (resp *http.Response, err error) {
	return HttpGetUsingSpecificClientWithUA(c, url, fmt.Sprintf("v2rayA/%v WebRequestHelper", conf.Version))
}

func HttpGetUsingSpecificClientWithUA(c *http.Client, url string, userAgent string) (resp *http.Response, err error) {
	return HttpGetUsingSpecificClientWithUAAndHeaders(c, url, userAgent, nil)
}

func HttpGetUsingSpecificClientWithUAAndHeaders(c *http.Client, url string, userAgent string, headers map[string]string) (resp *http.Response, err error) {
	return GetWithHeaders(context.Background(), c, url, userAgent, headers)
}

func GetWithHeaders(ctx context.Context, c *http.Client, url, userAgent string, headers map[string]string) (resp *http.Response, err error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return
	}
	//shadowrocket会有可能不清楚alterid的情况，影响aead是否启用的问题
	req.Header.Set("User-Agent", userAgent)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return c.Do(req)
}
