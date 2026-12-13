package main

import (
	"bufio"
	"flag"
	"fmt"
	"lab7/vectorclock"
	"log"
	"net/rpc"
	"os"
	"slices"
	"strconv"
	"strings"
)

// RPC matches exported struct fields, so these match the server's wire format.
type ClientPutArgs struct {
	Key   string
	Value string
}

type ClientGetArgs struct {
	Key string
}

type ClientGetReply struct {
	Value string
}

type ClientGetAllArgs struct {
}

type ClientGetAllReply struct {
	Stores map[int]vectorclock.Store
	FailedIds []int
}

type SleepArgs struct {
	NodeIdToSleep int
}

type SleepReply struct {
}

func main() {
	serverAddr := flag.String("addr", "localhost:5000", "node RPC address")
	flag.Parse()
	client, err := rpc.DialHTTP("tcp", *serverAddr)
	if err != nil {
		log.Fatalf("Failed to connect to node: %v", err)
	}
	defer client.Close()

	fmt.Printf("Connected to %s. Commands: put <key> <value>, get <key>, getAll, sleep <node_id>, wake <node_id>, quit\n", *serverAddr)
	scanner := bufio.NewScanner(os.Stdin)
	for fmt.Print("> "); scanner.Scan(); fmt.Print("> ") {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "quit", "exit":
			return
		case "sleep":
			if len(fields) < 2 {
				fmt.Println("Usage: sleep <node_id>")
				continue
			}
			nodeIdToSleep, _ :=  strconv.Atoi(fields[1])
			args := SleepArgs{ NodeIdToSleep: nodeIdToSleep } 
			if err := client.Call("Node.CoordinateSleepNode", &args, &struct{}{}); err != nil {
				fmt.Println("Sleep failed:", err)
			} else {
				fmt.Printf("Node %d slept\n", nodeIdToSleep)
			}

		case "wake":
			if len(fields) < 2 {
				fmt.Println("Usage: wake <node_id>")
				continue
			}
			nodeIdToWake, _ :=  strconv.Atoi(fields[1])
			args := SleepArgs{ NodeIdToSleep: nodeIdToWake } 
			if err := client.Call("Node.CoordinateWakeNode", &args, &struct{}{}); err != nil {
				fmt.Println("Wake failed:", err)
			} else {
				fmt.Printf("Node %d awoke\n", nodeIdToWake)
			}

		case "put":
			if len(fields) < 3 {
				fmt.Println("Usage: put <key> <value>")
				continue
			}
			args := ClientPutArgs{Key: fields[1], Value: strings.Join(fields[2:], " ")}
			if err := client.Call("Node.Put", &args, &struct{}{}); err != nil {
				fmt.Println("Put failed:", err)
			} else {
				fmt.Println("OK")
			}

		case "get":
			if len(fields) != 2 {
				fmt.Println("Usage: get <key>")
				continue
			}
			args := ClientGetArgs{Key: fields[1]}
			var reply ClientGetReply
			if err := client.Call("Node.Get", &args, &reply); err != nil {
				fmt.Println("Get failed:", err)
			} else {
				fmt.Println(reply.Value)
			}

		case "getAll":
			if len(fields) != 1 {
				fmt.Println("Usage: getAll")
				continue
			}
			args := new(ClientGetAllArgs)
			var reply ClientGetAllReply
			err := client.Call("Node.GetAll", args, &reply)

			if err != nil {
				fmt.Println("GetAll failed:", err)
				continue
			}
			for nodeId, store := range reply.Stores {
				if slices.Contains(reply.FailedIds, nodeId) {
					fmt.Println("~~~~~ Node", nodeId, "UNAVAILABLE ===========================")
					continue
				}
				fmt.Println("Node", nodeId, "===========================")
				for key, versions := range store.Data {
					fmt.Printf("  Key: %q\n", key)
					for i, version := range versions {
						fmt.Printf("    Version %d:\n", i)
						fmt.Printf("      Value: %q\n", version.Value)
						fmt.Printf("      Clock: %v\n", version.Clock)
						fmt.Printf("      TempHint: %d\n", version.TempHint)
						fmt.Printf("      Coordinator: %d\n", version.Coordinator)
					}
				}
			}

		default:
			fmt.Println("Commands: put <key> <value>, get <key>, getAll, quit")
		}
	}
	if err := scanner.Err(); err != nil {
		log.Fatal(err)
	}
}
