package main

import (
	"bufio"
	"flag"
	"fmt"
	"lab7/vectorclock"
	"log"
	"net/rpc"
	"os"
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
}

func main() {
	serverAddr := flag.String("addr", "localhost:5000", "node RPC address")
	flag.Parse()
	client, err := rpc.DialHTTP("tcp", *serverAddr)
	if err != nil {
		log.Fatalf("Failed to connect to node: %v", err)
	}
	defer client.Close()

	fmt.Printf("Connected to %s. Commands: put <key> <value>, get <key>, getAll, quit\n", *serverAddr)
	scanner := bufio.NewScanner(os.Stdin)
	for fmt.Print("> "); scanner.Scan(); fmt.Print("> ") {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "quit", "exit":
			return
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
