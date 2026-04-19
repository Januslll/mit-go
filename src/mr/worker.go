package mr

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io/ioutil"
	"log"
	"net/rpc"
	"os"
	"sort"
	"strconv"
)

// KeyValue is the intermediate data type produced by Map and consumed by Reduce.
type KeyValue struct {
	Key   string
	Value string
}

// ihash deterministically maps a key to a reduce bucket via FNV hash.
// Used as: ihash(key) % nReduce → which reduce task handles this key.
func ihash(key string) int {
	h := fnv.New32a()
	h.Write([]byte(key))
	return int(h.Sum32() & 0x7fffffff)
}

// Worker is the main loop: repeatedly request a task, execute it, report result.
// mapf and reducef are loaded from a plugin (.so file) by mrworker.go.
func Worker(mapf func(string, string) []KeyValue,
	reducef func(string, []string) string) {

	for {
		reply := reqTask()
		if reply.TaskDone {
			break
		}
		err := doTask(mapf, reducef, reply.Task)
		if err != nil {
			reportTask(reply.Task.TaskIndex, false)
			continue
		}
		reportTask(reply.Task.TaskIndex, true)
	}
}

// reqTask sends a HandleTaskReq RPC to the Master and returns the assigned task.
func reqTask() ReqTaskReply {
	args := ReqTaskArgs{WorkerStatus: true}
	reply := ReqTaskReply{}
	if ok := call("Master.HandleTaskReq", &args, &reply); !ok {
		log.Fatal("request task failed")
	}
	return reply
}

// reportTask sends a HandleTaskReport RPC to inform the Master of task completion.
func reportTask(taskIndex int, isDone bool) {
	args := ReportTaskArgs{
		WorkerStatus: true,
		TaskIndex:    taskIndex,
		IsDone:       isDone,
	}
	reply := ReportTaskReply{}
	call("Master.HandleTaskReport", &args, &reply)
}

// doTask dispatches to DoMapTask or DoReduceTask based on the task phase.
func doTask(mapf func(string, string) []KeyValue, reducef func(string, []string) string, task Task) error {
	switch task.TaskPhase {
	case MapPhase:
		return DoMapTask(mapf, task.FileName, task.TaskIndex, task.ReduceNum)
	case ReducePhase:
		return DoReduceTask(reducef, task.MapNum, task.TaskIndex)
	default:
		return fmt.Errorf("unknown task phase: %v", task.TaskPhase)
	}
}

// DoMapTask reads the input file, runs mapf, and writes intermediate files.
// For map task X with R reduce tasks, it produces files: mr-X-0, mr-X-1, ..., mr-X-(R-1).
// Each KV pair is routed to file mr-X-Y where Y = ihash(key) % R.
// Uses temp file + rename for atomic writes (crash safety).
func DoMapTask(mapf func(string, string) []KeyValue, fileName string, mapTaskIndex int, reduceNum int) error {
	file, err := os.Open(fileName)
	if err != nil {
		return fmt.Errorf("cannot open %v: %v", fileName, err)
	}
	content, err := ioutil.ReadAll(file)
	if err != nil {
		return fmt.Errorf("cannot read %v: %v", fileName, err)
	}
	file.Close()

	kva := mapf(fileName, string(content))

	for i := 0; i < reduceNum; i++ {
		intermediateFileName := intermediateName(mapTaskIndex, i)
		tmpFile, err := ioutil.TempFile("", "mr-tmp-*")
		if err != nil {
			return fmt.Errorf("cannot create temp file: %v", err)
		}
		enc := json.NewEncoder(tmpFile)
		for _, kv := range kva {
			if ihash(kv.Key)%reduceNum == i {
				enc.Encode(&kv)
			}
		}
		tmpFile.Close()
		os.Rename(tmpFile.Name(), intermediateFileName)
	}
	return nil
}

// DoReduceTask reads all intermediate files for this reduce task, aggregates values
// by key, calls reducef, and writes the final output.
// For reduce task Y with M map tasks, it reads: mr-0-Y, mr-1-Y, ..., mr-(M-1)-Y.
// Output goes to mr-out-Y. Uses temp file + rename for atomic writes.
func DoReduceTask(reducef func(string, []string) string, mapNum int, reduceTaskIndex int) error {
	res := make(map[string][]string)
	for i := 0; i < mapNum; i++ {
		intermediateFileName := intermediateName(i, reduceTaskIndex)
		file, err := os.Open(intermediateFileName)
		if err != nil {
			return fmt.Errorf("cannot open %v: %v", intermediateFileName, err)
		}
		dec := json.NewDecoder(file)
		for {
			var kv KeyValue
			if err := dec.Decode(&kv); err != nil {
				break
			}
			res[kv.Key] = append(res[kv.Key], kv.Value)
		}
		file.Close()
	}

	var keys []string
	for k := range res {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	tmpFile, err := ioutil.TempFile("", "mr-out-tmp-*")
	if err != nil {
		return fmt.Errorf("cannot create temp file: %v", err)
	}
	for _, k := range keys {
		output := reducef(k, res[k])
		fmt.Fprintf(tmpFile, "%v %v\n", k, output)
	}
	tmpFile.Close()

	outputFileName := outputName(reduceTaskIndex)
	os.Rename(tmpFile.Name(), outputFileName)
	return nil
}

// call sends an RPC request to the Master via Unix domain socket.
func call(rpcname string, args interface{}, reply interface{}) bool {
	sockname := masterSock()
	c, err := rpc.DialHTTP("unix", sockname)
	if err != nil {
		log.Fatal("dialing:", err)
	}
	defer c.Close()

	err = c.Call(rpcname, args, reply)
	if err == nil {
		return true
	}

	fmt.Println(err)
	return false
}

// intermediateName returns the intermediate file name for map task X, reduce task Y: "mr-X-Y".
func intermediateName(mapTaskIndex int, reduceTaskIndex int) string {
	return "mr" + "-" + strconv.Itoa(mapTaskIndex) + "-" + strconv.Itoa(reduceTaskIndex)
}

// outputName returns the final output file name for reduce task Y: "mr-out-Y".
func outputName(reduceTaskIndex int) string {
	return "mr-out-" + strconv.Itoa(reduceTaskIndex)
}
