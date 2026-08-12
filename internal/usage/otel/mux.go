package otel

import (
	"net/http"
	"strings"

	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"
)

func protocolMux(grpcHandler, httpHandler http.Handler) http.Handler {
	root := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		contentType := strings.ToLower(request.Header.Get("Content-Type"))
		if request.ProtoMajor == 2 && strings.HasPrefix(contentType, "application/grpc") {
			grpcHandler.ServeHTTP(writer, request)
			return
		}
		httpHandler.ServeHTTP(writer, request)
	})
	return h2c.NewHandler(root, &http2.Server{})
}
