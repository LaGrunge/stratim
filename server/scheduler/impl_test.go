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

package scheduler

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pubsub"
	"go.woodpecker-ci.org/woodpecker/v3/server/queue"
)

type recordingPubSub struct {
	topics   pubsub.Topics
	messages []pubsub.Message
}

func (r *recordingPubSub) Publish(_ context.Context, topics pubsub.Topics, m pubsub.Message) error {
	r.topics = topics
	r.messages = append(r.messages, m)
	return nil
}

func (r *recordingPubSub) Subscribe(context.Context, pubsub.Topics, pubsub.Receiver) error {
	return nil
}

// Listened: somebody always listens, the pipeline is published.
func (r *recordingPubSub) Listened(pubsub.Topics) bool { return true }

// TestPublishPipelineEventKey keys every pipeline event by its pipeline, so a
// queued older state of the same pipeline can be superseded.
func TestPublishPipelineEventKey(t *testing.T) {
	ps := &recordingPubSub{}
	s := NewScheduler(t.Context(), nil, nil, ps)

	repo := &model.Repo{ID: 3, IsSCMPrivate: true}
	require.NoError(t, s.PublishPipelineEvent(t.Context(), repo, &model.Pipeline{ID: 11}))
	require.NoError(t, s.PublishPipelineEvent(t.Context(), repo, &model.Pipeline{ID: 12}))

	require.Len(t, ps.messages, 2)
	assert.Equal(t, "pipeline.11", ps.messages[0].Key)
	assert.Equal(t, "pipeline.12", ps.messages[1].Key)
	assert.Equal(t, pubsub.Topics{pubsub.GetRepoTopic(repo): {}}, ps.topics, "a private repo is not published publicly")
}

// TestPrioritizeWorkflows moves the pending ones of the workflows given, and
// does nothing for none.
func TestPrioritizeWorkflows(t *testing.T) {
	q := queue.NewMemoryQueue(t.Context())
	s := NewScheduler(t.Context(), nil, q, nil)
	require.NoError(t, q.PushAtOnce(t.Context(), []*model.Task{{ID: "1"}, {ID: "2"}}))

	moved, err := s.PrioritizeWorkflows(t.Context(), nil)
	require.NoError(t, err)
	assert.Empty(t, moved)

	moved, err = s.PrioritizeWorkflows(t.Context(), []string{"2", "3"})
	require.NoError(t, err)
	assert.Equal(t, []string{"2"}, moved)
}

type recordingObserver struct {
	pipelines []int64
}

func (r *recordingObserver) Observe(_ *model.Repo, p *model.Pipeline) {
	r.pipelines = append(r.pipelines, p.ID)
}

// TestPublishPipelineEventObserved hands every published snapshot to the
// observer, the one StartPipeline publishes too.
func TestPublishPipelineEventObserved(t *testing.T) {
	observer := &recordingObserver{}
	q := queue.NewMemoryQueue(t.Context())
	s := NewScheduler(t.Context(), nil, q, &recordingPubSub{}, WithPipelineObserver(observer))

	repo := &model.Repo{ID: 3}
	require.NoError(t, s.PublishPipelineEvent(t.Context(), repo, &model.Pipeline{ID: 11}))
	require.NoError(t, s.StartPipeline(t.Context(), repo, &model.Pipeline{ID: 12}, nil))

	assert.Equal(t, []int64{11, 12}, observer.pipelines)
}

// orderObserver notes its name on a shared log for every snapshot.
type orderObserver struct {
	name string
	log  *[]string
}

func (o *orderObserver) Observe(_ *model.Repo, p *model.Pipeline) {
	*o.log = append(*o.log, fmt.Sprintf("%s:%d", o.name, p.ID))
}

// TestPublishPipelineEventObservers hands every snapshot to each observer,
// in the order they were given.
func TestPublishPipelineEventObservers(t *testing.T) {
	var log []string
	q := queue.NewMemoryQueue(t.Context())
	s := NewScheduler(t.Context(), nil, q, &recordingPubSub{},
		WithPipelineObserver(&orderObserver{name: "first", log: &log}),
		WithPipelineObserver(&orderObserver{name: "second", log: &log}))

	repo := &model.Repo{ID: 3}
	require.NoError(t, s.PublishPipelineEvent(t.Context(), repo, &model.Pipeline{ID: 11}))
	require.NoError(t, s.StartPipeline(t.Context(), repo, &model.Pipeline{ID: 12}, nil))

	assert.Equal(t, []string{"first:11", "second:11", "first:12", "second:12"}, log)
}

// listenedPubSub records as recordingPubSub does and tells whether anybody
// listens.
type listenedPubSub struct {
	recordingPubSub
	listened bool
}

func (l *listenedPubSub) Listened(pubsub.Topics) bool { return l.listened }

// TestPublishWorkflowEvent hands the observers the pipeline with the changed
// workflow alone, and reads the whole tree only when the WebUI listens: then
// it gets the whole pipeline.
func TestPublishWorkflowEvent(t *testing.T) {
	observer := &recordingObserver{}
	ps := &listenedPubSub{}
	s := NewScheduler(t.Context(), nil, nil, ps, WithPipelineObserver(observer))
	repo := &model.Repo{ID: 3, IsSCMPrivate: true}
	changed := &model.Workflow{ID: 1}
	trees := 0
	tree := func() ([]*model.Workflow, error) {
		trees++
		return []*model.Workflow{changed, {ID: 2}}, nil
	}

	p := &model.Pipeline{ID: 11, Workflows: []*model.Workflow{changed}}
	require.NoError(t, s.PublishWorkflowEvent(t.Context(), repo, p, tree))
	assert.Equal(t, []int64{11}, observer.pipelines, "observed")
	assert.Zero(t, trees, "nobody listens: no tree read")
	assert.Empty(t, ps.messages)

	ps.listened = true
	require.NoError(t, s.PublishWorkflowEvent(t.Context(), repo, p, tree))
	assert.Equal(t, 1, trees)
	require.Len(t, ps.messages, 1)
	assert.Contains(t, string(ps.messages[0].Data), `"id":2`, "the whole pipeline is published")
	assert.Len(t, p.Workflows, 1, "the pipeline given is left as it is")
}

// TestPublishWorkflowEventTreeFails: the observers have the change, the
// WebUI's subscribers get nothing and the error is told.
func TestPublishWorkflowEventTreeFails(t *testing.T) {
	observer := &recordingObserver{}
	ps := &listenedPubSub{listened: true}
	s := NewScheduler(t.Context(), nil, nil, ps, WithPipelineObserver(observer))
	broken := errors.New("store away")
	err := s.PublishWorkflowEvent(t.Context(), &model.Repo{ID: 3, IsSCMPrivate: true}, &model.Pipeline{ID: 11},
		func() ([]*model.Workflow, error) { return nil, broken })
	require.ErrorIs(t, err, broken)
	assert.Equal(t, []int64{11}, observer.pipelines)
	assert.Empty(t, ps.messages)
}

// TestPublishWorkflowEventPublic: a public repo's pipeline goes to the
// public topic too, and a subscriber of it alone is one that listens.
func TestPublishWorkflowEventPublic(t *testing.T) {
	ps := &topicPubSub{listens: pubsub.PublicTopic}
	s := NewScheduler(t.Context(), nil, nil, ps)
	repo := &model.Repo{ID: 3, ForgeVisibility: model.VisibilityPublic}
	require.NoError(t, s.PublishWorkflowEvent(t.Context(), repo, &model.Pipeline{ID: 11},
		func() ([]*model.Workflow, error) { return nil, nil }))
	require.Len(t, ps.messages, 1, "published")
	assert.Equal(t, pubsub.Topics{pubsub.PublicTopic: {}, pubsub.GetRepoTopic(repo): {}}, ps.topics)
}

// topicPubSub records as recordingPubSub does; one topic is listened to.
type topicPubSub struct {
	recordingPubSub
	listens string
}

func (p *topicPubSub) Listened(topics pubsub.Topics) bool {
	_, ok := topics[p.listens]
	return ok
}

// TestTopicsOf publishes the pipelines of a repo publicly only when anyone
// may read it: not those of an internal repo, nor of a private one whose
// forge repo is public.
func TestTopicsOf(t *testing.T) {
	for _, tc := range []struct {
		name   string
		repo   *model.Repo
		public bool
	}{
		{"public", &model.Repo{ID: 1, ForgeVisibility: model.VisibilityPublic}, true},
		{"internal", &model.Repo{ID: 2, ForgeVisibility: model.VisibilityInternal}, false},
		{"private, public on the forge", &model.Repo{ID: 3, ForgeVisibility: model.VisibilityPrivate}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			topics := topicsOf(tc.repo)
			_, public := topics[pubsub.PublicTopic]
			assert.Equal(t, tc.public, public)
			assert.Contains(t, topics, pubsub.GetRepoTopic(tc.repo))
		})
	}
}
