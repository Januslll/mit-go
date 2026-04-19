package mr

import "time"

// TaskStatus represents the lifecycle state of a task.
type TaskStatus string

// TaskPhase represents which phase the MapReduce job is in.
type TaskPhase string

type TimeDuration time.Duration

const (
	TaskStatusReady   TaskStatus = "ready"
	TaskStatusQueue   TaskStatus = "queue"
	TaskStatusRunning TaskStatus = "running"
	TaskStatusFinish  TaskStatus = "finish"
	TaskStatusErr     TaskStatus = "error"
)

const (
	MapPhase    TaskPhase = "map"
	ReducePhase TaskPhase = "reduce"
)

const (
	Nanosecond     time.Duration = 1
	Microsecond                  = 1000 * Nanosecond
	Millisecond                  = 1000 * Microsecond
	Second                       = 1000 * Millisecond
	Minute                       = 60 * Second
	Hour                         = 60 * Minute
	MaxTaskRunTime               = 10 * Second // Worker must finish within 10s, otherwise Master re-assigns the task
)

// Task is the unit of work sent from Master to Worker via RPC.
type Task struct {
	TaskPhase TaskPhase // which phase: map or reduce
	MapNum    int       // total number of map tasks (reduce needs this to read all intermediate files)
	ReduceNum int       // total number of reduce tasks (map needs this to partition output)
	TaskIndex int       // index of this task within its phase
	FileName  string    // input file name (only used in map phase)
	IsDone    bool
}

// ReqTaskArgs is the argument for the HandleTaskReq RPC (Worker → Master).
type ReqTaskArgs struct {
	WorkerStatus bool
}

// ReqTaskReply is the reply for the HandleTaskReq RPC (Master → Worker).
type ReqTaskReply struct {
	Task     Task // the assigned task
	TaskDone bool // true if all tasks are done and worker should exit
}

// ReportTaskArgs is the argument for the HandleTaskReport RPC (Worker → Master).
type ReportTaskArgs struct {
	WorkerStatus bool
	TaskIndex    int  // which task was completed/failed
	IsDone       bool // true = success, false = failure
}

// ReportTaskReply is the reply for the HandleTaskReport RPC (Master → Worker).
type ReportTaskReply struct {
	MasterAck bool
}
