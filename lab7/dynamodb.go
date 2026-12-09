package main

import (
	"fmt"
	"math/rand"
	"slices"
	"sort"

	// "hash/fnv"
	"log"
	"net/http"
	"net/rpc"
	"os"

	// "slices"
	// "sort"
	"strconv"
	"sync"
	"time"

	"lab7/vectorclock"
)

//coordinator handles looking at temp node (sloppy quorum and hinted handoff) to get info back to revived node, the node itself won't know

//what should we set our fail time, and x_time, y_time, variables to?
//note: x_time = increment heartbeat, y_time = send membership, fail_time = if not manually killing nodes can set time to kill
const (
	X_TIME    = 1 //increments heartbeat counter every x seconds
	Y_TIME    = 2 //send membership table every y seconds
	//time for node to fail, from slides log(N) = log(8) = 3
)
var failTime = float64(3 * Y_TIME)
var Z_TIME = CrashTime()

// gossip/membership protocol structs, they need to be uppercase omg
type Membership struct {
	Id      int
	HbCount int64
	Time    float64
	Alive   bool
}

type GossipArgs struct { //sending request
	Members map[int]Membership
}

type GossipReply struct { //leave empty
}

type Node struct {
	id         	int
	totalNodes 	int // includes dead peers
	port       	int
	peers      	map[int]*rpc.Client
	membership     map[int]Membership //membership table
	consistentHash *ConsistentHash
	neighbors	[2]int //two randomly assigned neighbors per node
	mu 			sync.Mutex //mutex lock so two neighbors don't call combineTables at once
}

// Common RPC request/reply definitions
type PutArgs struct {
	Key   string
	Value string
}

type PutReply struct {
}

type GetArgs struct {
	Key string
}

type GetReply struct {
	Value string
}

type GetAllArgs struct {
}

type GetAllReply struct {
	Store vectorclock.Store
}

type ClientGetAllArgs struct {
}

type ClientGetAllReply struct {
	Stores map[int]vectorclock.Store
}

type CliArgs struct {
	id, N int
}

const BASE_PORT int = 5000 //18080
const MAX_RETRIES int = 10
const NUM_VIRTUAL_NODES_PER_PHYS_NODE int = 4
const NUM_REPLICAS int = 3

func ParseArgs() CliArgs {
	argv := os.Args[1:]
	// Get id from command line argument
	if len(argv) != 2 {
		log.Fatal("Usage: go run raft.go <ID> <N>")
	}
	id, err := strconv.Atoi(argv[0])
	if err != nil {
		log.Fatal("Found Error", err)
	} else if id < 0 || id > 999 {
		log.Fatal("id must an int between [0, 999], but was ", id)
	}
	N, err := strconv.Atoi(argv[1])
	if err != nil {
		log.Fatal("Found Error", err)
	} else if N < 1 || N > 999 {
		log.Fatal("N must be within [0, 999] but was ", N)
	}

	if id >= N {
		log.Fatal("id (", id, ") is errneously greater than N (", N, ")")
	}

	return CliArgs{id: id, N: N}
}

func initNode(args CliArgs) *Node { // Go garbage collector means don't need to worry about dangling pointer like in C
	time := float64(time.Now().UnixNano()) / float64(time.Second)
	node := new(Node)
	node.id = args.id
	node.port = BASE_PORT + args.id
	node.totalNodes = args.N
	node.peers = make(map[int]*rpc.Client, args.N)

	//should we just combine the Membership struct into the Node struct, and then node.membership = make(map[int]Node, args.N)
	//so that the membership table is actually a table of nodes with id indexes, but rn its table of Membership structs with id indexes
	node.membership = make(map[int]Membership, args.N)
	node.membership[node.id] = Membership{ //init self membership
		Id: node.id, HbCount: 0, Time: time, Alive: true,
	}

	//rand returns array int[2] of both neighbors ids
	node.neighbors = node.InitializeNeighbors()

	// set up the consistent hash ring
	node.consistentHash = NewConsistentHash(args.N, NUM_VIRTUAL_NODES_PER_PHYS_NODE)
	for i := range args.N {
		node.consistentHash.Add(i)
	}

	return node
}

//
// Gossip Funcs
//

// Generate random crash time from 10-60 seconds
func CrashTime() int {
	rand.Seed(time.Now().UnixNano())
	max := 60
	min := 15
	return rand.Intn(max-min) + min
}

//from lab5, tweaked a little
func RandInt(totNodes int) int {
	rand.Seed(time.Now().UnixNano())
	//rand.New(rand.NewSource())
	return rand.Intn(totNodes)
}

//figure out rand stuff later i dont gaf
func (node *Node) InitializeNeighbors() [2]int {
	neighbor1 := RandInt(node.totalNodes)
	for neighbor1 == node.id {
		neighbor1 = RandInt(node.totalNodes)
	}
	neighbor2 := RandInt(node.totalNodes)
	for neighbor1 == neighbor2 || neighbor2 == node.id {
		neighbor2 = RandInt(node.totalNodes)
	}
	return [2]int{neighbor1, neighbor2}
}

// heartbeat/gossip funcs
func (node *Node) incrementHb() {
	self := node.membership[node.id]
	self.HbCount++
	self.Time = float64(time.Now().UnixNano()) / float64(time.Second)
	self.Alive = true
	node.membership[node.id] = self
}

//from lab5, slightly modified for GossipArgs
func (node *Node) CombineTables(incoming GossipArgs, reply *GossipReply) error {
	for id, receiving := range incoming.Members { //iterate through node ids in membership table
		old, exists := node.membership[id] //check if have node in membership table
		if exists {
			if receiving.HbCount > old.HbCount { //update membership entry
				receiving.Time = float64(time.Now().UnixNano()) / float64(time.Second)
				node.membership[id] = receiving
			}
		} else { //add to membership table
			receiving.Time = float64(time.Now().UnixNano()) / float64(time.Second)
			node.membership[id] = receiving
		}
	}

	return nil
}

//gossip round func to send to two random neighbors (if same as last lab)

// actual gossipRPC function to connect to the client and send
func (node *Node) GossipRPC(peerId int, args GossipArgs, reply *GossipReply) {
	peers, exist := node.peers[peerId] //adding this b/c when have no client connection & peers not setup, is nil and segfaults
	if !exist || peers == nil{
		fmt.Printf("Node %d: no connection to peer %d found\n", node.id, peerId)
		return
	}

	//call CombineTables function immediately, but might want to add mutex lock for when two neighbors want to 
	node.mu.Lock()
	if err := node.peers[peerId].Call("Node.CombineTables", args, reply); err != nil {
		fmt.Println("Error: Node.CombineTables()", err) 
	}
	node.mu.Unlock()
}

// checkFailures() from lab5 should be pretty similar
func (node *Node) CheckFailures() {
	for nodeId, member := range node.membership {
		curTime := float64(time.Now().UnixNano()) / float64(time.Second)
			if nodeId == node.id {
				continue
			}
			if member.Alive && (curTime - member.Time ) > failTime {
				member.Alive = false
			}
	}
}

func (node *Node) PrintMsg(msg string) {
	fmt.Println("[ NODE", node.id, "] -", msg)
}

//
// Client
//

func (node *Node) Get(req *GetArgs, reply *GetReply) error {
	node_id_with_key, err := node.consistentHash.Get(req.Key)
	if err != nil {
		return fmt.Errorf("Key '%s' not found!", req.Key)
	}

	err = node.peers[node_id_with_key].Call("KV.Get", req, reply)
	if err != nil {
		return fmt.Errorf("Key '%s' not found!", req.Key)
	}
	return nil
}

func (node *Node) Put(req *PutArgs, reply *PutReply) error {
	c := node.consistentHash // for brevity
	node_id_for_key, err := c.Get(req.Key)

	err = node.peers[node_id_for_key].Call("KV.Put", req, reply)
	if err != nil {
		log.Fatal("error:", err)
	}

	// put in the 2 replicas as well (into different physical nodes)
	targetH := cHash(req.Key)
	idx := sort.Search(len(c.hashSortedKeys),
		func(i int) bool { return c.hashSortedKeys[i] >= targetH })
	if idx >= len(c.hashSortedKeys) { //if its at the end of ring
		idx = 0
	}

	physNodeIDsKeyPutIn := []int{node_id_for_key}
	for range NUM_REPLICAS - 1 {
		idx = (idx + 1) % len(c.hashSortedKeys)
		for slices.Contains(physNodeIDsKeyPutIn, c.circleRing[c.hashSortedKeys[idx]]) {
			idx = (idx + 1) % len(c.hashSortedKeys)
		}
		replicaNodeId, _ := c.circleRing[c.hashSortedKeys[idx]]
		err = node.peers[replicaNodeId].Call("KV.Put", req, reply)
		if err != nil {
			log.Fatal("error:", err)
		}
	}

	return nil
}

func (node *Node) GetAll(req *ClientGetAllArgs, reply *ClientGetAllReply) error {
	reply.Stores = make(map[int]vectorclock.Store)
	for i := range node.totalNodes {
		nodeReq := new(GetAllArgs)
		nodeReply := new(GetAllReply)
		err := node.peers[i].Call("KV.GetAll", nodeReq, nodeReply)
		if err != nil {
			fmt.Printf("Error: Node '%d' not available!", i)
			continue
		}
		reply.Stores[i] = nodeReply.Store
	}
	return nil
}

//
// Server
//
//type VectorClock map[string]uint64 //compare for updates; (node, counter) pair

type KV struct {
	mu     sync.Mutex
	nodeId int
	store  *vectorclock.Store
}

func (kv *KV) Get(args *GetArgs, reply *GetReply) error {
	kv.mu.Lock()
	defer kv.mu.Unlock()

	versions := kv.store.GetVersions(args.Key)
	if len(versions) <= 0 {
		return fmt.Errorf("Key '%s' not found!", args.Key)
	}

	//TODO: do the version reconciliation before returning the value
	reply.Value = versions[len(versions)-1].Value
	return nil
}

func (kv *KV) Put(args *PutArgs, reply *PutReply) error {
	kv.mu.Lock()
	defer kv.mu.Unlock()

	//TODO: how to input the vector clock for this object?
	kv.store.PutVersion(args.Key, args.Value, nil)
	fmt.Println("[ NODE", kv.nodeId, "] -", "put", args.Key, ":", args.Value)
	return nil
}

func (kv *KV) GetAll(args *GetAllArgs, reply *GetAllReply) error {
	kv.mu.Lock()
	defer kv.mu.Unlock()

	reply.Store = *kv.store

	return nil
}
 
func main() {
	args := ParseArgs()
	node := initNode(args)
	kv := new(KV)
	kv.store = vectorclock.NewStore()
	kv.nodeId = args.id

	rpc.Register(node) // register node with `rpc.DefaultServer`
	rpc.Register(kv)
	rpc.HandleHTTP() // register an HTTP handler for RPC communication

	// listen and serve requests to the default HTTP server
	addr := "localhost:" + strconv.Itoa(node.port)
	wg := new(sync.WaitGroup)
	wg.Go(func() {
		err := http.ListenAndServe(addr, nil)
		if err != nil {
			log.Fatalf("Node %d listen error: %v", node.id, err)
		}
	})
	time.Sleep(time.Second)

	// now connect to the other nodes
	for i := range args.N {
		peerAddr := "localhost:" + strconv.Itoa(BASE_PORT+i)

		var peer *rpc.Client
		var err error
		for range MAX_RETRIES { // continuous for loop for retrying
			peer, err = rpc.DialHTTP("tcp", peerAddr)
			if err == nil {
				break
			}
			// fmt.Println("Waiting for node ", i, "'s server to setup")
			time.Sleep(200 * time.Millisecond)
		}
		if err != nil {
			node.PrintMsg(fmt.Sprintf("Failed to connect to node %d: %v", i, err))
			//continue //commenting this out b/c if fails to connect we get segfaults for running other funcs like rpc
			os.Exit(0)
		}
		node.peers[i] = peer
		msg := fmt.Sprintf("Connected to node %d\n", i)
		node.PrintMsg(msg)
	}
	time.Sleep(time.Duration(3) * time.Second)

	//do we do time.AfterFunc() stuff to call gossip funcs? like from lab5 or do we want a better way
	wg.Add(1)
	time.AfterFunc(time.Second*X_TIME, func() { node.runAfterX() })
	time.AfterFunc(time.Second*Y_TIME, func() { node.runAfterY() })
	time.AfterFunc(time.Second*time.Duration(Z_TIME), func() { node.runAfterZ() })

	wg.Wait() // keep at end of main to keep the nodes running forever
}

//Lab 5 Funcs
//from lab5, slightly tweaked variable names, and made node func
func (node *Node) runAfterX() {
	//increment heartbeat every x seconds
	node.incrementHb()
	//fmt.Printf("Node %d: heartbeat incremented to %d\n", id, node.Hbcounter) //commented out for cleaner debugging screen

	//reschedule for next x seconds
	time.AfterFunc(time.Second*X_TIME, node.runAfterX)
}

//from lab5, slightly tweaked variable names, and made node func
func (node *Node) runAfterY() {
	//every y seconds each node sends its current heartbeat/membership table to its 2 neighbors
	//a node receives a table and updates it local info

	args := GossipArgs {node.membership}
	reply := GossipReply {}
	//send our table to 2 neighbors
	for _, nID := range node.neighbors {
		//sendMessage(server, nID, **membership)
		node.GossipRPC(nID, args, &reply)
	}

	//read and merge incoming gossip, with new functionality RPC cals CombineTables directly so i don't think we need any of this
	//newMembership := readMessages(server, id)
	//node.CombineTables(newMembership, &reply)
	node.printMembership()
	node.CheckFailures()

	//reschedule for next y secs
	time.AfterFunc(time.Second*Y_TIME, func() { node.runAfterY() })
}

//from lab5, slightly tweaked variable names, and made node func
func (node *Node) runAfterZ() {
	//simulate one node failing every z secs
	self_membership := node.membership[node.id] //can't modify cuz returns copy of struct
	self_membership.Alive = false
	node.membership[node.id] = self_membership //set to modified copy
	fmt.Printf("Node %d died.\n", node.id)
	time.Sleep(time.Duration(9) * time.Second) //is this enough time?
	//just sleep the node longer then the fail time
}

//from lab5, slightly tweaked variable names, and made node func
func (node *Node) printMembership() {
	members := node.membership
	fmt.Printf("<<<<<MEMBERSHIP TABLE>>>>>\n")
	for _, val := range members {
		status := "is Alive"
		if !val.Alive {
			status = "is Dead"
		}
		fmt.Printf("Node %d has hb %d, time %.1f and %s\n", val.Id, val.HbCount, val.Time, status)
	}
	fmt.Println("")
}
