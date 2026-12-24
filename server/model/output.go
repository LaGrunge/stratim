// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package model

import (
	"fmt"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
)

// BlobState is where a blob is in its life: it only goes forward.
type BlobState string

const (
	// BlobPending: its key was given out, nothing tells that it was written.
	BlobPending BlobState = "pending"
	// BlobStored: it was seen in the store of blobs, nothing refers to it.
	BlobStored BlobState = "stored"
	// BlobReady: a set of files has it.
	BlobReady BlobState = "ready"
	// BlobDead: nothing refers to it, nothing may any more, its object is to be
	// deleted.
	BlobDead BlobState = "dead"
	// BlobDeleted: its object was deleted. Its row stays until nobody can be
	// writing the key any more, and the object is deleted once more then.
	BlobDeleted BlobState = "deleted"
)

// Blob is an object of the store of blobs. The same content may be in more
// than one.
type Blob struct {
	ID int64 `xorm:"pk autoincr 'id'"`
	// Key is a random one, never used again.
	Key    string `xorm:"NOT NULL VARCHAR(100) UNIQUE 'blob_key'"`
	SHA256 string `xorm:"NOT NULL VARCHAR(64) INDEX 'sha256'"`
	Size   int64  `xorm:"NOT NULL 'size'"`
	// StoreID is the store its object is in, see blob.ID: another one does not
	// have it.
	StoreID string `xorm:"NOT NULL VARCHAR(64) 'store_id'"`
	// RepoID is the repo it was written for first; the sets of others may
	// have it too. StepID and Attempt are the run of the step that was to write
	// it: no other is given its key.
	RepoID  int64     `xorm:"NOT NULL 'repo_id'"`
	StepID  int64     `xorm:"NOT NULL INDEX 'step_id'"`
	Attempt int       `xorm:"NOT NULL 'attempt'"`
	State   BlobState `xorm:"NOT NULL VARCHAR(10) INDEX(blob_state) 'state'"`
	Created int64     `xorm:"NOT NULL INDEX(blob_state) 'created'"`
}

// TableName return database table name for xorm.
func (Blob) TableName() string { return "blobs" }

// FileSet is a set of files that expires as one. It has one owner, now an
// output of a step, that has it expire and is gone with it: nothing else is to
// refer to it. Who wants the files for longer makes a set of its own with the
// same blobs, which is what sets share.
type FileSet struct {
	ID     int64 `xorm:"pk autoincr 'id'"`
	RepoID int64 `xorm:"NOT NULL 'repo_id'"`
	// Expires is when it is deleted, 0 for at once.
	Expires int64 `xorm:"NOT NULL INDEX 'expires'"`
	Created int64 `xorm:"NOT NULL 'created'"`
}

// TableName return database table name for xorm.
func (FileSet) TableName() string { return "file_sets" }

// FileEntry is a file of a FileSet. The ids of a set are in the order of the
// paths.
type FileEntry struct {
	ID    int64  `xorm:"pk autoincr 'id'"`
	SetID int64  `xorm:"NOT NULL UNIQUE(file_path) 'set_id'"`
	Path  string `xorm:"NOT NULL TEXT 'path'"`
	// PathHash is the SHA-256 of Path, which finds it: no database takes two
	// paths for the same by it, nor is it too long for an index.
	PathHash string `xorm:"NOT NULL VARCHAR(64) UNIQUE(file_path) 'path_hash'"`
	BlobID   int64  `xorm:"NOT NULL INDEX 'blob_id'"`
	// Mode has the permission bits of the file.
	Mode int `xorm:"NOT NULL 'mode'"`
}

// TableName return database table name for xorm.
func (FileEntry) TableName() string { return "file_entries" }

// StoredFile is a file of a set with where its content is.
type StoredFile struct {
	ID   int64  `xorm:"'id'"`
	Path string `xorm:"'path'"`
	Mode int    `xorm:"'mode'"`
	// Key is that of its blob in the store StoreID.
	Key     string `xorm:"'blob_key'"`
	StoreID string `xorm:"'store_id'"`
	SHA256  string `xorm:"'sha256'"`
	Size    int64  `xorm:"'size'"`
}

// OutputState is what became of an output of a step.
type OutputState string

const (
	// OutputPending: the step has it declared, its agent did not tell of it
	// yet.
	OutputPending OutputState = "pending"
	// OutputKept: its files are kept, until they expire.
	OutputKept OutputState = proto.OutputKept
	// OutputEmpty: no file was where it is.
	OutputEmpty OutputState = proto.OutputEmpty
	// OutputSkipped: it is not kept of a step that ended so.
	OutputSkipped OutputState = proto.OutputSkipped
	// OutputFailed: its files could not be kept; the Reason tells why.
	OutputFailed OutputState = proto.OutputFailed
)

// StepOutput is an output a step declares, from when an agent takes its
// workflow.
type StepOutput struct {
	ID         int64 `xorm:"pk autoincr 'id'"`
	PipelineID int64 `xorm:"NOT NULL INDEX 'pipeline_id'"`
	StepID     int64 `xorm:"NOT NULL UNIQUE(step_output) 'step_id'"`
	// Attempt is which run of the step it is of, from 1.
	Attempt int    `xorm:"NOT NULL DEFAULT 1 UNIQUE(step_output) 'attempt'"`
	Name    string `xorm:"NOT NULL VARCHAR(64) UNIQUE(step_output) 'name'"`
	// When is the outcome of the step its files are kept after: always, success
	// or failure; empty if not known.
	When   string      `xorm:"NOT NULL DEFAULT '' VARCHAR(10) 'kept_when'"`
	State  OutputState `xorm:"NOT NULL VARCHAR(10) INDEX 'state'"`
	Reason string      `xorm:"TEXT 'reason'"`
	// FromBase tells that the paths of its files are relative to the base of the
	// workspace, not to the working directory of the workflow.
	FromBase bool `xorm:"NOT NULL DEFAULT false 'from_base'"`
	// Keep is for how many seconds its files are kept.
	Keep int64 `xorm:"NOT NULL 'keep'"`
	// SetID has the files of one kept. Digest is the SHA-256 of what is in it:
	// the same files have the same. Files and Size are of them all.
	SetID  int64  `xorm:"NOT NULL DEFAULT 0 'set_id'"`
	Digest string `xorm:"NOT NULL DEFAULT '' VARCHAR(64) 'digest'"`
	Files  int    `xorm:"NOT NULL DEFAULT 0 'files'"`
	Size   int64  `xorm:"NOT NULL DEFAULT 0 'size'"`
	// Path is that of its file, if it has one only.
	Path    string `xorm:"TEXT 'path'"`
	Expires int64  `xorm:"NOT NULL DEFAULT 0 'expires'"`
	Created int64  `xorm:"NOT NULL 'created'"`
	Updated int64  `xorm:"NOT NULL 'updated'"`
}

// TableName return database table name for xorm.
func (StepOutput) TableName() string { return "step_outputs" }

// OutputOf is the output of the name that the attempt of a step made, nil if there
// is none.
func OutputOf(outputs []*StepOutput, name string, attempt int) *StepOutput {
	for _, o := range outputs {
		if o.Name == name && o.Attempt == attempt {
			return o
		}
	}
	return nil
}

// OutputWait is how long after the end of its step the files of an output are
// waited for.
const OutputWait = 10 * time.Minute

// OnItsWay tells whether its agent may still send the files of the output at now;
// ended is when its step did, or its workflow if that was later, 0 for not yet.
func (o *StepOutput) OnItsWay(ended, now int64) bool {
	return o != nil && o.State == OutputPending && (ended == 0 || now < ended+int64(OutputWait/time.Second))
}

// Lack tells why there are no files of the output at now, in words; "" if there
// are, or if they are on their way. All who need the files ask here: a step that has
// them as input, and the plan of a restart. For ended see OnItsWay.
func (o *StepOutput) Lack(ended, now int64) string {
	switch {
	case o == nil:
		return "the server was not told of it"
	case o.OnItsWay(ended, now):
		return ""
	case o.State == OutputPending:
		return fmt.Sprintf("the agent of the step did not send its files within %d minutes", int(OutputWait.Minutes()))
	case o.State == OutputEmpty:
		return "the step left no files for it"
	case o.State == OutputSkipped:
		return "it is not kept after the outcome the step had"
	case o.State != OutputKept:
		return "its files could not be kept: " + o.Reason
	case o.Expires <= now:
		return "its files expired on " + time.Unix(o.Expires, 0).UTC().Format("2006-01-02 15:04 UTC")
	}
	return ""
}

// WorkflowFiles are the files kept of the outputs of a workflow, counted.
type WorkflowFiles struct {
	WorkflowID int64 `xorm:"'id'"`
	Files      int   `xorm:"'files'"`
	Size       int64 `xorm:"'size'"`
}

// OutputFile is a file an agent tells to be in an output.
type OutputFile struct {
	Path   string
	SHA256 string
	Size   int64
	Mode   int
}

// OutputResult is what an agent tells of an output: its State, of one kept
// the Files, in the order of their paths, and their Digest, of one failed the
// Reason.
type OutputResult struct {
	Name   string
	State  OutputState
	Reason string
	Digest string
	Files  []OutputFile
}

// Size is that of its files.
func (r *OutputResult) Size() int64 {
	var n int64
	for _, f := range r.Files {
		n += f.Size
	}
	return n
}

// OutputAgentTooOld is the Reason of an output that failed only because the
// agent that took its workflow keeps none: with another agent it is pending
// again.
const OutputAgentTooOld = "the agent is of a version that keeps no outputs"

// OutputAttemptOver is the Reason of an output not told of before its attempt
// ended without its end: the step runs again, and has another one for that.
const OutputAttemptOver = "the agent was lost before it sent the files, the step runs again"

// BlobScope tells which blobs a step may use without writing them: those ready
// in the store that its repo has written or has in a set, or any with AnyRepo;
// those stored that its repo wrote; and those pending that the step was given.
type BlobScope struct {
	StoreID string
	RepoID  int64
	StepID  int64
	Attempt int
	AnyRepo bool
}

// BlobLimit is what the blobs that a run of a step was given since, and that no
// set has, may come to.
type BlobLimit struct {
	Since int64
	Files int
	Size  int64
}

// PendingOutput has what tells whether an output still can be kept.
type PendingOutput struct {
	ID        int64       `xorm:"'id'"`
	StepID    int64       `xorm:"'step_id'"`
	StepState StatusValue `xorm:"'step_state'"`
	Finished  int64       `xorm:"'finished'"`
}
