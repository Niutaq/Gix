//go:build !js || !wasm

package utilities

import (
	"context"
	"log"
	"net"
	"time"

	"gioui.org/app"

	pb "github.com/Niutaq/Gix/api/proto/v1"
	"storj.io/drpc/drpcconn"
)

// StartDRPCStream establishes a connection to the dRPC server and processes streaming rate updates in real-time.
func StartDRPCStream(window *app.Window, state *AppState, drpcURL string) {
	for {
		log.Printf("Connecting to dRPC server at %s...", drpcURL)
		conn, err := net.Dial("tcp", drpcURL)
		if err != nil {
			log.Printf("dRPC dial error: %v. Retrying in 5s...", err)
			time.Sleep(5 * time.Second)
			continue
		}

		drpcConn := drpcconn.New(conn)
		client := pb.NewDRPCRatesServiceClient(drpcConn)

		stream, err := client.StreamRates(context.Background(), &pb.StreamRatesRequest{})
		if err != nil {
			log.Printf("dRPC stream error: %v. Retrying in 5s...", err)
			state.IsConnected.Store(false)
			if err := drpcConn.Close(); err != nil {
				log.Printf("Error closing dRPC connection (stream error): %v", err)
			}
			time.Sleep(5 * time.Second)
			continue
		}

		log.Println("Connected to dRPC stream!")
		state.IsConnected.Store(true)
		processStreamUpdates(window, state, stream)

		state.IsConnected.Store(false)
		if err := drpcConn.Close(); err != nil {
			log.Printf("Error closing dRPC connection (stream end): %v", err)
		}
		time.Sleep(1 * time.Second)
	}
}

// FetchAllRatesRPC performs a single dRPC call to fetch all rates for the given currency.
func FetchAllRatesRPC(window *app.Window, state *AppState, drpcURL string, currency string) {
	defer func() {
		state.IsLoading.Store(false)
		window.Invalidate()
	}()

	conn, err := net.Dial("tcp", drpcURL)
	if err != nil {
		log.Printf("FetchAllRatesRPC dial error: %v", err)
		return
	}

	drpcConn := drpcconn.New(conn)
	defer func() {
		if err := drpcConn.Close(); err != nil {
			log.Printf("Error closing dRPC connection: %v", err)
		}
	}()

	client := pb.NewDRPCRatesServiceClient(drpcConn)

	log.Printf("Fetching all rates via dRPC for %s...", currency)
	resp, err := client.GetAllRates(context.Background(), &pb.RateRequest{Currency: currency})
	if err != nil {
		log.Printf("FetchAllRatesRPC call error: %v", err)
		return
	}

	updateStateWithRates(state, resp.Results, currency)

	SaveCache(state)
	log.Printf("Fetched %d rates via dRPC.", len(resp.Results))
}

func processStreamUpdates(window *app.Window, state *AppState, stream pb.DRPCRatesService_StreamRatesClient) {
	for {
		rate, err := stream.Recv()
		if err != nil {
			log.Printf("dRPC receive error: %v", err)
			return
		}

		UpdateStateWithRate(window, state, rate)
	}
}
