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
	"encoding/json"
	"lab7/vectorclock"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

//coordinator handles looking at temp node (sloppy quorum and hinted handoff) to get info back to revived node, the node itself won't know

//what should we set our fail time, and x_time, y_time, variables to?
//note: x_time = increment heartbeat, y_time = send membership, fail_time = if not manually killing nodes can set time to kill
const (
	X_TIME    = 1 //increments heartbeat counter every x seconds
	Y_TIME    = 2 //send membership table every y seconds
	//time for node to fail, from slides log(N) = log(8) = 3
)
var tempFailTime = float64(3 * Y_TIME) //for checking if a node is temporarily dead (potentiallly perm)
var permFailTime = float64(10* Y_TIME) //for checking if node perm dead
var Z_TIME = CrashTime() //for node to temporarily die after Z_time

//status states: Alive, TempFail, and PermFail, for combineTables to check
type NodeState int
const (
	Alive NodeState = iota
	TempFail
	PermFail
)

// gossip/membership protocol structs, they need to be uppercase omg
type Membership struct {
	Id      int
	HbCount int64
	Time    float64
	//if want to check perm and temp failure in combinetables need to add status to membership struct
	Status NodeState
}

type GossipArgs struct { //sending request
	Members map[int]Membership
}

type GossipReply struct { //leave empty
	Dead [5]int; //gossip rpc will return reply w/these lists, after checking if node took too long (perm dead), or if used to be tempfail and is now alive
	Revived [5]int; //max dead nodes can be 4, but need 5 for indexing
}

type Node struct {
	id         	int
	totalNodes 	int // includes dead peers
	port       	int
	peers      	map[int]*rpc.Client
	membership     map[int]Membership //membership table
	consistentHash *ConsistentHash
	neighbors	[2]int //two randomly assigned neighbors per node
	tempFailure bool //for temp failure, to bypass runAfter funcs when sleeping
	mu 			sync.Mutex //mutex lock so two neighbors don't call combineTables at once
	kv			*KV
	permFailedNodeIds []int
}

// Common RPC request/reply definitions
type ClientPutArgs struct {
	Key   string
	Value string
}

type PutArgs struct {
	Key   string
	Value string
	TempHint int
	Coordinator int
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
	FailedIds []int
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

	//table of Membership structs with id indexes
	node.membership = make(map[int]Membership, args.N)
	node.membership[node.id] = Membership{ //init self membership
		Id: node.id, HbCount: 0, Time: time, Status: Alive,
	}

	//rand returns array int[2] of both neighbors ids
	node.neighbors = node.InitializeNeighbors()

	// set up the consistent hash ring
	node.consistentHash = NewConsistentHash(args.N, NUM_VIRTUAL_NODES_PER_PHYS_NODE)
	for i := range args.N {
		node.consistentHash.Add(i)
	}

	node.permFailedNodeIds = make([]int, 0)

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

//figure out rand stuff later idk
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
	self.Status = Alive
	node.membership[node.id] = self
}

//called from gossipRPC, node doing gossipRPC instead makes peer/neighbor call CombineTables
func (node *Node) CombineTables(incoming GossipArgs, reply *GossipReply) error {
	node.mu.Lock()
	defer node.mu.Unlock()
	//do i check for node.tempFailure here? in case it's just recieved RPC but also just temporarily went down?
	if(node.tempFailure){
		return fmt.Errorf("Node %d is temporarily down\n", node.id)
	}

	//check for each node in membership table, if current membership node is temp failure, but incoming membership node is permanent, then call merkle tree stuff
	for id, receiving := range incoming.Members { //iterate through node ids in membership table
		old, exists := node.membership[id] //check if have node in membership table
		if exists { //always check permFail, only check tempFail if heartbeat is newer than current
			if(old.Status == TempFail) && (receiving.Status == Alive){ //if revived, need to do tempfail recovery
				//add list of id's of recovered nodes, and return in reply maybe
				reply.Revived[id] = 1
				node.tempFailureRecovery(old.Id) //testing to see if doing recovery immedatiely will fix
			} else if(old.Status == TempFail) && (receiving.Status == PermFail){ //if dead, need to do permfail recovery
				//add list of dead nodes, and return in reply
				reply.Dead[id] = 1
				//node.CoordinatePermFailureRecovery(old.Id) //testing
			}
			if receiving.HbCount > old.HbCount { //update membership entry
				receiving.Time = float64(time.Now().UnixNano()) / float64(time.Second)
				node.membership[id] = receiving
			}
		} else { //add to membership table
			//do we need to checl any permfail or tempfail if doesn't exist in current node membership table yet?
			receiving.Time = float64(time.Now().UnixNano()) / float64(time.Second)
			node.membership[id] = receiving
		}
	}

	return nil
}

// actual gossipRPC function to connect to the client and send
func (node *Node) GossipRPC(peerId int, args GossipArgs, reply *GossipReply) {
	peers, exist := node.peers[peerId] //adding this b/c when have no client connection & peers not setup, is nil and segfaults
	if !exist || peers == nil{
		fmt.Printf("Node %d: no connection to peer %d found\n", node.id, peerId)
		return
	}

	//call CombineTables function immediately, but might want to add mutex lock for when two neighbors sending at once
	//moved to CombineTables
	if err := node.peers[peerId].Call("Node.CombineTables", args, reply); err != nil {
		//RPC connection is shutting down for some reason, adding node names to debug
		fmt.Printf("Error: RPC Connection from Node %d to Node %d failed Node.CombineTables(): %v\n", node.id, peerId, err) 
	}
}

// checkFailures() from lab5 should be pretty similar
func (node *Node) CheckFailures() {
	node.mu.Lock() //need to lock all instances of accessing membership table cuz always updating
	defer node.mu.Unlock()
	for nodeId, member := range node.membership {
		curTime := float64(time.Now().UnixNano()) / float64(time.Second)
			if nodeId == node.id {
				continue
			}
			if(curTime - member.Time ) > permFailTime{ //setting to perm dead
				member.Status = PermFail
				node.membership[nodeId] = member //b/c struct is copy so have to set oops
				node.mu.Unlock()
				fmt.Printf("Node %d permanantly failed\n", nodeId)
				if (node.id == 0){
					if !slices.Contains(node.permFailedNodeIds, nodeId) {
						node.permFailedNodeIds = append(node.permFailedNodeIds, nodeId)
						node.CoordinatePermFailureRecovery(nodeId)
					}
				}
				node.mu.Lock()
			} else if (member.Status == Alive) && (curTime - member.Time ) > tempFailTime{ //setting to temp dead before perm dead
				member.Status = TempFail
				node.membership[nodeId] = member
				fmt.Printf("Node %d temporarily failed\n", nodeId)
			}
	}
}

func (node *Node) PrintMsg(msg string) {
	fmt.Println("[ NODE", node.id, "] -", msg)
}

//
// Coordinator
//

type PingArgs struct {
}

type GetReplicaIdsForKeyReply struct {
	physNodeIds []int
	tempHint int
}

func (node *Node) GetReplicaIdsForKey(key string) GetReplicaIdsForKeyReply {
	c := node.consistentHash // for brevity

	// get hash of key and idx of first virtual node it should go into
	targetH := cHash(key)
	idx := sort.Search(len(c.hashSortedKeys),
	func(i int) bool { return c.hashSortedKeys[i] >= targetH })
	if idx >= len(c.hashSortedKeys) { //if its at the end of ring
		idx = 0
	}
	
	var reply GetReplicaIdsForKeyReply
	// put into the first 3 physical nodes that aren't failed. Assumes only 1 node is failed at a time
	reply.physNodeIds = []int{}
	var candidatePhysNodeID int
	reply.tempHint = -1
	for len(reply.physNodeIds) < NUM_REPLICAS {
		candidatePhysNodeID = c.circleRing[c.hashSortedKeys[idx]]
		node.mu.Lock()
		nodeCandidate, exists := node.membership[candidatePhysNodeID]
		node.mu.Unlock() //would hang when continued without unlocking so moved up here
		if exists && nodeCandidate.Status == TempFail{
			reply.tempHint = candidatePhysNodeID
			idx = (idx + 1) % len(c.hashSortedKeys) // % included to allow wrapping around the hash ring
			continue
		} else if exists && nodeCandidate.Status == PermFail {
			idx = (idx + 1) % len(c.hashSortedKeys) // % included to allow wrapping around the hash ring
			continue
		}

		// don't add again if physNode has already has this key put in
		if !slices.Contains(reply.physNodeIds, candidatePhysNodeID) {
			err := node.peers[candidatePhysNodeID].Call("KV.Ping", &PingArgs{}, &PingArgs{}) //wanna add temporary failure stuff for put and get requests
			if err != nil {
				if err.Error() == "tempFailed" {
					reply.tempHint = candidatePhysNodeID
					idx = (idx + 1) % len(c.hashSortedKeys)
					continue
				}
				fmt.Printf("KV.Ping to node %d failed: %v", candidatePhysNodeID, err) //changed from fatal b/c closed client connection
			}
			reply.physNodeIds = append(reply.physNodeIds, candidatePhysNodeID)	
		}
		idx = (idx + 1) % len(c.hashSortedKeys) // % included to allow wrapping around the hash ring
	}
	return reply
}

// TODO: add alive check using the membership.
// TODO: add code that gets the key's value from the next replica node if the coordinator node is failed
func (node *Node) Get(req *GetArgs, reply *GetReply) error {
	node_id_with_key, err := node.consistentHash.Get(req.Key)
	//check node.membershiplist[node_id_for_key].tempFailure ?
	if err != nil {
		return fmt.Errorf("Key '%s' not found!", req.Key)
	}
	//add code to search for next physical node and grab the data that mightve been temporarily put int from sloppy quorum
	err = node.peers[node_id_with_key].Call("KV.Get", req, reply)
	if err != nil {
		return fmt.Errorf("Key '%s' not found!", req.Key)
	}
	return nil
}

func (node *Node) Put(req *ClientPutArgs, reply *PutReply) error {
	kvReq := PutArgs{
		Key: req.Key,
		Value: req.Value,
		TempHint: -1,
		Coordinator: -1, // placeholder for now
	}

	physNodeIdsReply := node.GetReplicaIdsForKey(req.Key)
	
	for i, physNodeId := range physNodeIdsReply.physNodeIds {
		if i == 0 {
			kvReq.Coordinator = physNodeId
		} else if i == NUM_REPLICAS - 1 {
			kvReq.TempHint = physNodeIdsReply.tempHint
		}
		err := node.peers[physNodeId].Call("KV.Put", kvReq, reply) //wanna add temporary failure stuff for put and get requests
		if err != nil {
			return fmt.Errorf("KV.Put to node %d failed: %v", physNodeId, err) //changed from fatal b/c closed client connection
		}
	}
	return nil
}

//master node

func (node *Node) GetAll(req *ClientGetAllArgs, reply *ClientGetAllReply) error {
	reply.Stores = make(map[int]vectorclock.Store)
	reply.FailedIds = make([]int, 0)
	for i := range node.totalNodes {
		nodeReq := new(GetAllArgs)
		nodeReply := new(GetAllReply)
		err := node.peers[i].Call("KV.GetAll", nodeReq, nodeReply)
		if err != nil {
			if err.Error() == "tempFailed" {
				reply.FailedIds = append(reply.FailedIds, i)
			} else {
				fmt.Printf("Error: Node '%d' not available!", i)
				continue
			}
		}
		reply.Stores[i] = nodeReply.Store
	}
	return nil
}

// only root node (0) runs this
// for every key in dead node's store, calls KV.Put for the new physical replica node that's next
// on the consistent hashing so each key gets back up to 3 physical replicas
func (node *Node) CoordinatePermFailureRecovery(permFailedNodeId int) error {
	logPath := filepath.Join("logs", fmt.Sprintf("node_%d.json", permFailedNodeId))

	byteData, err := os.ReadFile(logPath)
	if err != nil {
		return err
	}
	var failedStore vectorclock.Store
	err = json.Unmarshal(byteData, &failedStore)
	if err != nil {
		return err
	}

	for key, versions := range failedStore.Data {
		version := versions[len(versions)-1]

		physNodeReply := node.GetReplicaIdsForKey(key)

		req := PutArgs{
			Key: key,
			Value: version.Value,
			TempHint: physNodeReply.tempHint,
			Coordinator: physNodeReply.physNodeIds[0],
		}
		reply := PutReply{}
		newReplicaId := physNodeReply.physNodeIds[len(physNodeReply.physNodeIds)-1]
		err = node.peers[newReplicaId].Call("KV.Put", &req, &reply)
		if err != nil {
			fmt.Printf("Error in CoordinatePermFailureRecovery when calling KV.Put (to node %d) for key: %s, value: %s", newReplicaId, key, version.Value)
			return err
		}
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
	tempFailure bool // same as the Node.tempFailure
}

func (kv *KV) Ping(args *PingArgs, reply *PingArgs) error {
	if kv.tempFailure {
		return fmt.Errorf("tempFailed")
	}
	return nil
}

//if versions are different, then can't return anyting "system is down"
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

//TODO: have to make a log for each node (5 logs), upon recieving put requests
//node that handles sloppy quorum (chosen) and dead node, does merkle tree
//if coordinator node fails, 
func (kv *KV) Put(args *PutArgs, reply *PutReply) error {
	kv.mu.Lock()
	defer kv.mu.Unlock()
	//node chosen in sloppy quoroum will call put() to give back to revived node

	if kv.tempFailure {
		return fmt.Errorf("tempFailed")
	}

	kv.store.PutVersion(args.Key, args.Value, args.TempHint, args.Coordinator, nil)

	err := kv.WriteStoreToLog()
	if err != nil {
		fmt.Println("[ NODE", kv.nodeId, "] -", "ERROR writing log when attempting to put", args.Key, ":", args.Value)
	}

	fmt.Println("[ NODE", kv.nodeId, "] -", "put", args.Key, ":", args.Value, "- TempHint:", args.TempHint, "- Coordinator:", args.Coordinator)
	return nil
}

func (kv *KV) GetAll(args *GetAllArgs, reply *GetAllReply) error {
	kv.mu.Lock()
	defer kv.mu.Unlock()

	if kv.tempFailure {
		return fmt.Errorf("tempFailed")
	}

	reply.Store = *kv.store

	return nil
}

func (kv *KV) WriteStoreToLog() error {
	dir := "logs"

	data, err := json.MarshalIndent(kv.store, "", "  ")
	if err != nil {
		return err
	}

	path := filepath.Join(dir, fmt.Sprintf("node_%d.json", kv.nodeId))
	err = os.WriteFile(path, data, 0644)
	if err != nil {
		return err
	}

	return nil
}

//
// Failure Recovery
//

func (node *Node) tempFailureRecovery(failedId int){
	//check this node store, loop through to see if any data has hint field (not -1), if not just return
		//if data has hint field (id to send to) call KV.Put() to the node

		//maybe make a copy of store Data map, with the key and versions b/c wanna delete a version 
		//but can't delete while looping through
		copyVersions := make(map[string][]vectorclock.Version)
		for key, versions := range node.kv.store.Data{
			for _, ver := range versions{
				if ver.TempHint == failedId{
					copyVersions[key] = append(copyVersions[key], ver)				}
			}
		}

		for key, versions := range copyVersions{
			for _, ver := range versions{ //have to check each version? :(
				hintHandoff := ver.TempHint
				if(hintHandoff != -1){
					req := PutArgs{Key: key, Value: ver.Value, TempHint: -1, Coordinator: ver.Coordinator}
					reply := PutReply{}
					err := node.peers[failedId].Call("KV.Put", &req, &reply) //rpc to put to revived node
					if err != nil {
						fmt.Printf("Handoff to node %d failed: %v\n", failedId, err)
						continue //so don't delete handoff if failed
					}
					//can't delete immediately cuz still looping through??
					delete(node.kv.store.Data, key) //delete entire key?
					
					err = node.kv.WriteStoreToLog() //write updated kv to store afted deleting hinted one
					if err != nil{
						fmt.Printf("Error writing handoff updates to store: %v\n", err)
					}
				}
			}
		}
}

//
// Node Funcs
//
func main() {
	args := ParseArgs()
	node := initNode(args)
	kv := new(KV)
	kv.store = vectorclock.NewStore()
	kv.nodeId = args.id
	node.kv = kv

	rpc.Register(node) // register node with `rpc.DefaultServer`
	rpc.Register(kv)
	rpc.HandleHTTP() // register an HTTP handler for RPC communication

	// listen and serve requests to the default HTTP server
	addr := "localhost:" + strconv.Itoa(node.port)
	wg := new(sync.WaitGroup)
	wg.Go(func() {
		err := http.ListenAndServe(addr, nil)
		if err != nil {
			log.Fatalf("Node %d listen error: %v", node.id, err) //fix this later in case node goes down have to do perm failure solution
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
	//add if tempfail then just time.AfterFunc, and don't increment
	node.mu.Lock() //so doesn't update during CombineTables or something, consistency
	defer node.mu.Unlock()
	if(!node.tempFailure){
		node.incrementHb()
	}
	//reschedule for next x seconds
	time.AfterFunc(time.Second*X_TIME, node.runAfterX)
}

//gossip round func to send to two random neighbors (is same as lab 5)
func (node *Node) runAfterY() {
	//every y seconds each node sends its current heartbeat/membership table to its 2 neighbors
	if(node.tempFailure){ //don't do any gossip and reschedule for temp failure
		time.AfterFunc(time.Second*Y_TIME, func() { node.runAfterY() })
		return
	}
	//node.neighbors = node.InitializeNeighbors() //if we want more consistent gossip, not just half baked lab4 implementation lol
	//make copy of membership so doesn't accidentally read while getting updated
	node.mu.Lock()
	nodeMembership := make(map[int]Membership)
	for id, member := range node.membership{
		nodeMembership[id] = member
	}
	node.mu.Unlock()
	args := GossipArgs {nodeMembership}
	//do we have to init list of dead and revived nodes?? for recieving back
	reply := GossipReply {}
	//send our table to 2 neighbors, check both replies
	for _, nID := range node.neighbors {
		node.GossipRPC(nID, args, &reply)
		//note: in temp fail function have to iterate through store and see if any of the KV data has a hint (not -1)
		if(reply.Revived != [5]int{}){ //if perm dead list isn't empty/all 0's
			//for everything in list need to call temp failure func
			for idx, recovered := range reply.Revived {
				if(recovered == 1){
					node.tempFailureRecovery(idx)
				}
			}
		}
		if(reply.Dead != [5]int{}){ //if perm dead list isn't empty/all 0's
			//for everything in list call perm failure func
			for idx, died := range reply.Dead {
				if(died == 1){
					node.CoordinatePermFailureRecovery(idx) //?maybe
				}
			}
		}
	}

	node.CheckFailures() //perhaps should be doing temo failure recovery after checkfailures too??
	//b/c checkfailures changes some status to permFail or permFail??
	node.printMembership()

	//reschedule for next y secs
	time.AfterFunc(time.Second*Y_TIME, func() { node.runAfterY() })
}

//temporary failure func
func (node *Node) runAfterZ() {
	if node.id == -1 { // band-aid patch to make sure no node uses this
		node.mu.Lock()
		node.tempFailure = true
		node.mu.Unlock()
		fmt.Printf("Node %d died.\n", node.id)
		time.Sleep(time.Duration(15) * time.Second) //is this enough time?
		//time.AfterFunc(time.Second*Z_TIME, func() { node.runAfterZ() }) //do we want to reschedule temp fail?
		//just sleep the node longer then the fail time
		node.tempFailure = false
		fmt.Printf("Node %d revived.\n", node.id)
	}
}

type SleepArgs struct {
	NodeIdToSleep int
}

type SleepReply struct {
}

func (node *Node) CoordinateSleepNode(args *SleepArgs, reply *SleepReply) error {
	return node.peers[args.NodeIdToSleep].Call("Node.SleepNode", args, reply)
}

func (node *Node) SleepNode(args *SleepArgs, reply *SleepReply) error {
	node.mu.Lock()
	node.tempFailure = true
	node.kv.tempFailure = true
	node.mu.Unlock()
	fmt.Printf("Node %d slept.\n", node.id)
	
	return nil
}

func (node *Node) CoordinateWakeNode(args *SleepArgs, reply *SleepReply) error {
	return node.peers[args.NodeIdToSleep].Call("Node.WakeNode", args, reply)
}

func (node *Node) WakeNode(args *SleepArgs, reply *SleepReply) error {
	node.mu.Lock()
	node.tempFailure = false
	node.kv.tempFailure = false
	self := node.membership[node.id]
	self.Status = Alive
	node.membership[node.id] = self
	node.mu.Unlock()
	fmt.Printf("Node %d awoken.\n", node.id)

	return nil
}

//added permanent failure func
func (node *Node) permanentFailure() {
	//simulate node permanently failing by exiting
	fmt.Printf("Node %d died.\n", node.id)
	os.Exit(1)
}

//from lab5, slightly tweaked variable names, and made node func
func (node *Node) printMembership() {
	members := node.membership
	node.mu.Lock() //nodes are printing in between each others membership tables, will this slow down tho?
	defer node.mu.Unlock()
	fmt.Printf("<<<<<NODE %d MEMBERSHIP TABLE>>>>>\n", node.id)
	for _, val := range members {
		status := "is Alive"
		if !(val.Status == Alive) {
			status = "is Dead"
		}
		fmt.Printf("Node %d has hb %d, time %.1f and %s\n", val.Id, val.HbCount, val.Time, status)
	}
	fmt.Println("")
}
