package mr

import (
	"log"
	"net"
	"net/http"
	"net/rpc"
	"os"
	"sync"
	"time"
)

// TaskState tracks the runtime status and timing of a single task.
type TaskState struct {
	Status    TaskStatus
	StartTime time.Time
}

// Master coordinates the MapReduce job: assigns tasks, tracks progress,
// handles timeouts, and transitions between Map and Reduce phases.
type Master struct {
	TaskChan  chan Task    // buffered channel serving as the task queue
	Files     []string    // input file list
	MapNum    int         // number of map tasks (= number of input files)
	ReduceNum int         // number of reduce tasks
	TaskPhase TaskPhase   // current phase: MapPhase or ReducePhase
	TaskState []TaskState // per-task state array (re-created when switching phases)
	Mutex     sync.Mutex  // protects TaskState from concurrent RPC access
	IsDone    bool        // true when all reduce tasks are finished
}

// MakeMaster creates a Master, initializes map-phase state, and starts the RPC server.
// Called by mrmaster.go with input file list and desired number of reduce tasks.
func MakeMaster(files []string, nReduce int) *Master {
	m := Master{}
	m.IsDone = false
	m.Files = files
	m.MapNum = len(files)
	m.ReduceNum = nReduce
	m.TaskPhase = MapPhase
	m.TaskState = make([]TaskState, m.MapNum)
	m.TaskChan = make(chan Task, 10)
	for k := range m.TaskState {
		m.TaskState[k].Status = TaskStatusReady
	}
	m.server()
	return &m
}

// server starts the RPC server on a Unix domain socket so Workers can connect.
func (m *Master) server() {
	rpc.Register(m)
	rpc.HandleHTTP()
	sockname := masterSock()
	os.Remove(sockname) // remove stale socket file from previous runs
	l, e := net.Listen("unix", sockname)
	if e != nil {
		log.Fatal("listen error:", e)
	}
	go http.Serve(l, nil)
}

// masterSock returns the Unix socket file path shared between Master and Workers.
func masterSock() string {
	return "mr-socket"
}

// HandleTaskReq is the RPC handler for worker task requests.
// It blocks on TaskChan until a task is available, then marks it as Running.
func (m *Master) HandleTaskReq(args *ReqTaskArgs, reply *ReqTaskReply) error {
	task, ok := <-m.TaskChan
	if !ok {
		// channel closed → all tasks done
		reply.TaskDone = true
		return nil
	}
	m.Mutex.Lock()
	defer m.Mutex.Unlock()
	reply.Task = task
	m.TaskState[task.TaskIndex].Status = TaskStatusRunning
	m.TaskState[task.TaskIndex].StartTime = time.Now()
	return nil
}

// HandleTaskReport is the RPC handler for worker task completion reports.
func (m *Master) HandleTaskReport(args *ReportTaskArgs, reply *ReportTaskReply) error {
	m.Mutex.Lock()
	defer m.Mutex.Unlock()
	if args.IsDone {
		m.TaskState[args.TaskIndex].Status = TaskStatusFinish
	} else {
		m.TaskState[args.TaskIndex].Status = TaskStatusErr
	}
	reply.MasterAck = true
	return nil
}

// Done is called periodically by mrmaster.go (every ~1 second).
// It scans all task states, enqueues ready/failed tasks, checks timeouts,
// and handles phase transitions (Map→Reduce→Done).
func (m *Master) Done() bool {
	ret := false
	finished := true

	m.Mutex.Lock()
	defer m.Mutex.Unlock()
	for key, ts := range m.TaskState {
		switch ts.Status {
		case TaskStatusReady:
			finished = false
			m.addTask(key)
		case TaskStatusQueue:
			finished = false
		case TaskStatusRunning:
			finished = false
			m.checkTask(key)
		case TaskStatusFinish:
			// done, skip
		case TaskStatusErr:
			finished = false
			m.addTask(key)
		default:
			panic("unexpected task status")
		}
	}

	if finished {
		if m.TaskPhase == MapPhase {
			// all map tasks done → switch to reduce phase
			m.initReduceTask()
		} else {
			// all reduce tasks done → job complete
			m.IsDone = true
			close(m.TaskChan)
		}
	} else {
		m.IsDone = false
	}
	ret = m.IsDone
	return ret
}

// initReduceTask transitions from map to reduce phase by resetting task states.
func (m *Master) initReduceTask() {
	m.TaskPhase = ReducePhase
	m.IsDone = false
	m.TaskState = make([]TaskState, m.ReduceNum)
	for k := range m.TaskState {
		m.TaskState[k].Status = TaskStatusReady
	}
}

// addTask enqueues a task into TaskChan using a goroutine to avoid blocking
// while holding the mutex (which would cause deadlock if the channel is full).
func (m *Master) addTask(taskIndex int) {
	m.TaskState[taskIndex].Status = TaskStatusQueue
	task := Task{
		FileName:  "",
		MapNum:    len(m.Files),
		ReduceNum: m.ReduceNum,
		TaskIndex: taskIndex,
		TaskPhase: m.TaskPhase,
		IsDone:    false,
	}
	if m.TaskPhase == MapPhase {
		task.FileName = m.Files[taskIndex]
	}
	go func() { m.TaskChan <- task }()
}

// checkTask re-enqueues a task if it has been running longer than MaxTaskRunTime,
// assuming the assigned worker has crashed or is too slow.
func (m *Master) checkTask(taskIndex int) {
	timeDuration := time.Now().Sub(m.TaskState[taskIndex].StartTime)
	if timeDuration > MaxTaskRunTime {
		m.addTask(taskIndex)
	}
}
