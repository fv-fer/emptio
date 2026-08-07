// Command api-gateway is the stateless reverse proxy entrypoint for the
// emptio marketplace. It forwards /api/v1/* traffic to the backend services.
package main

import (
	"github.com/fv-fer/emptio/internal/pkg/serverutil"
	"github.com/fv-fer/emptio/services/api-gateway/internal/router"
)

func main() {
	_ = serverutil.Run(serverutil.Options{
		ServiceName: "api-gateway",
		Routes:      router.RegisterRoutes,
	})
}
