// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package view

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/perm"
	"go.woodpecker-ci.org/woodpecker/v3/server/queue"
	"go.woodpecker-ci.org/woodpecker/v3/server/scheduler"
)

// The reasons of a Waiting.
const (
	// WaitingNoMatchingAgent: no agent has its labels.
	WaitingNoMatchingAgent = "no_matching_agent"
	// WaitingOrgAgentsOnly: only agents of the server have its labels, and the
	// organization takes none but its own.
	WaitingOrgAgentsOnly = "org_agents_only"
	// WaitingAgentsOffline: the agents with its labels are silent or turned off.
	WaitingAgentsOffline = "agents_offline"
	// WaitingNoCapableAgent: none of the agents connected with its labels is able
	// to do what it needs.
	WaitingNoCapableAgent = "no_capable_agent"
	// WaitingAgentStarting: none there takes it, but one was added just now and did not
	// connect yet.
	WaitingAgentStarting = "agent_starting"
	// WaitingHost: it asks for a host, and whether an agent is there is not known.
	WaitingHost = "host"
	// WaitingAllBusy: the agents it may run on have no place free.
	WaitingAllBusy = "all_busy"
	// WaitingLimit: as many run as its concurrency limit allows.
	WaitingLimit = "concurrency_limit"
	// WaitingWorkflow: another workflow has to end first.
	WaitingWorkflow = "workflow"
	// WaitingPaused: an admin paused the queue.
	WaitingPaused = "queue_paused"
)

// Waiting is why a workflow does not start, as of the answer: it changes without an
// event.
type Waiting struct {
	// Reason is no_matching_agent, org_agents_only, agents_offline, no_capable_agent,
	// agent_starting, host, all_busy, concurrency_limit, workflow or queue_paused. There
	// may be more later.
	Reason string `json:"reason"`
	// Title tells it in a sentence, Message tells more, for people.
	Title   string `json:"title"`
	Message string `json:"message"`
	// Since is when it began to wait for an agent, or for the limit.
	Since string `json:"since,omitempty"`
	// QueuedAt is since when it waits for no other workflow, whatever it waited for since:
	// a pause of the queue or another reason does not change it.
	QueuedAt string `json:"queued_at,omitempty"`
	// Labels are those no agent has, as name=value, of no_matching_agent.
	Labels []string `json:"labels,omitempty"`
	// Places are how many workflows the agents it may run on take at once, and
	// PlacesTaken how many of them are taken, of all_busy.
	Places      int `json:"places,omitempty"`
	PlacesTaken int `json:"places_taken,omitempty"`
	// Ahead is how many workflows of other pipelines those agents get before it, of
	// all_busy.
	Ahead int `json:"ahead,omitempty"`
	// Workflows are those that have to end first, of workflow.
	Workflows []string `json:"workflows,omitempty"`
	// OrgAgentsOnly: agents of the server could take it now, but its organization took
	// none but its own when the run was made. A new run goes by the setting of then.
	OrgAgentsOnly bool `json:"org_agents_only,omitempty"`
	// SettingsOf is where the principal may change the agents, or the queue: org or
	// server; left out for who may not.
	SettingsOf string `json:"settings_of,omitempty"`
	// SettingsForge is the ID of the forge of that organization, when it is another than
	// that of the principal.
	SettingsForge int64 `json:"settings_forge,omitempty"`
} //	@name	Waiting

// An agent tells it is there every 10 s: one silent for longer is away.
const agentSilentAfter = 2 * time.Minute

// An agent that never connected so long after it was added is not starting any more.
const agentStartsWithin = 15 * time.Minute

// waitingOf tells why the workflows of the pipeline that did not start do not, by id.
// It reads the agents once, if one waits for one.
func (s *Service) waitingOf(a *Access, repo *model.Repo, p *model.Pipeline, now time.Time) map[int64]*Waiting {
	if s.AgentWaits == nil || p.Status == model.StatusBlocked {
		return nil
	}
	waiting := make(map[int64]*Waiting)
	queued := make(map[string]*model.Workflow)
	for _, w := range p.Workflows {
		if w.State != model.StatusPending {
			continue
		}
		if names := waitsFor(p, w); len(names) > 0 {
			waiting[w.ID] = waitsForOthers(names)
			continue
		}
		queued[fmt.Sprint(w.ID)] = w
	}
	if len(queued) == 0 {
		return waiting
	}
	waits := s.AgentWaits.Waits(p.ID)
	if waits == nil {
		return waiting
	}
	why := &whyWaits{Waits: waits, repo: repo, now: now, see: s.agentsSeen(a, repo), orgAgents: s.OrgAgents, groups: make(map[string]*waitGroup)}
	for i, t := range waits.Tasks {
		w := queued[t.Task.ID]
		if w == nil || t.Task.PipelineID != p.ID {
			continue
		}
		if !waits.Paused && !t.Limited && why.agents == nil {
			agents, err := a.Store().AgentsOf(repo.OrgID)
			if err != nil {
				log.Warn().Err(err).Msg("view: cannot read the agents")
				return waiting
			}
			why.agents = agentsPolling(agents)
		}
		if told := why.of(i, t); told != nil {
			told.at(t)
			if told.SettingsOf == string(model.SettingsOrg) && a.user != nil && a.user.ForgeID != repo.ForgeID {
				told.SettingsForge = repo.ForgeID
			}
			waiting[w.ID] = told
		}
	}
	return waiting
}

func (w *Waiting) at(t queue.WaitingTask) {
	w.Since, w.QueuedAt = TimeAt(t.Since.Unix()), TimeAt(t.Queued.Unix())
}

// waitsForOthers: names are those that are known, if any is.
func waitsForOthers(names []string) *Waiting {
	of := "others"
	if len(names) > 0 {
		of = listOf(names)
	}
	return &Waiting{
		Reason: WaitingWorkflow, Title: fmt.Sprintf("It waits for %s.", of), Message: "What it depends on has to end first.", Workflows: names,
	}
}

// agentsSeen tells whose agents the principal may see, and change: those who may not
// are told how many there are. A membership that does not hold any more counts for
// nothing, and the forge is asked for it again. The organization is the one whose agents
// are read: the owner a repo has by its name may be another one already.
func (s *Service) agentsSeen(a *Access, repo *model.Repo) (sees struct{ org, server bool }) {
	if a.user == nil || a.bot != nil {
		return sees
	}
	sees.server = a.user.Admin
	org, err := a.Store().OrgGet(repo.OrgID)
	if err != nil {
		log.Warn().Err(err).Int64("org_id", repo.OrgID).Msg("view: cannot read the organization of the agents")
		return sees
	}
	is, _ := perm.InOrg(a.user, org, func() (*model.OrgPerm, error) {
		if s.Memberships == nil {
			return nil, nil
		}
		known, _, holds := s.Memberships(a.user, org.Name)
		if known == nil || !holds {
			a.dueOrgs = append(a.dueOrgs, org)
			return nil, nil
		}
		return known, nil
	})
	sees.org = is.Admin
	return sees
}

// whyWaits tells why the tasks of a repo wait. Those that ask for the same are
// looked at once.
type whyWaits struct {
	*queue.Waits
	repo *model.Repo
	now  time.Time
	see  struct{ org, server bool }
	// orgAgents: the organization may add agents.
	orgAgents bool
	agents    []*seenAgent
	groups    map[string]*waitGroup
	// asks are what each of the tasks asks for, see asksOf.
	asks []string
}

// seenAgent is an agent with what it polls with.
type seenAgent struct {
	*model.Agent
	polls rpc.Filter
}

func agentsPolling(agents []*model.Agent) []*seenAgent {
	seen := make([]*seenAgent, 0, len(agents))
	for _, a := range agents {
		polls, err := scheduler.FilterOf(a)
		if err != nil { // it is given nothing
			log.Warn().Err(err).Int64("agent_id", a.ID).Msg("view: cannot read the labels of the agent")
			continue
		}
		seen = append(seen, &seenAgent{a, polls})
	}
	return seen
}

// waitGroup are the tasks of the repo that ask for the same.
type waitGroup struct {
	// why is their reason; nil if an agent has a place: it is given one at once.
	why *Waiting
	// may are the agents they may run on.
	may []*seenAgent
	// ahead are the tasks before the first counted ones that these agents get too, all and
	// by their pipeline.
	ahead, counted int
	aheadOf        map[int64]int
	// fits keeps whether the agents get a task, by what it asks for.
	fits map[string]bool
}

func asksOf(t *model.Task) string { return fmt.Sprint(t.Labels, t.Requires) }

func allAsks(tasks []queue.WaitingTask) []string {
	asks := make([]string, len(tasks))
	for i, t := range tasks {
		asks[i] = asksOf(t.Task)
	}
	return asks
}

func (y *whyWaits) of(i int, t queue.WaitingTask) *Waiting {
	switch {
	case y.Paused:
		return y.paused()
	case t.Limited:
		return &Waiting{
			Reason: WaitingLimit, Title: fmt.Sprintf("Its limit is reached: %d at once.", t.Task.ConcurrencyLimit),
			Message: "The file of the workflow sets the limit; others of its group run or come first.",
		}
	}
	if y.asks == nil {
		y.asks = allAsks(y.Tasks)
	}
	g := y.groups[y.asks[i]]
	if g == nil {
		g = &waitGroup{fits: make(map[string]bool), aheadOf: make(map[int64]int)}
		g.why, g.may = y.agentsFor(t.Task)
		y.groups[y.asks[i]] = g
	}
	if g.why == nil {
		return nil
	}
	told := *g.why
	if told.Reason == WaitingAllBusy {
		told.Ahead = y.ahead(g, i)
		told.Message = aheadWords(told.Ahead)
	}
	return &told
}

func (y *whyWaits) paused() *Waiting {
	told := &Waiting{Reason: WaitingPaused, Title: "The queue is paused.", Message: "An admin of the server paused it: nothing starts until it goes on."}
	if y.see.server {
		told.SettingsOf = string(model.SettingsServer)
	}
	return told
}

func aheadWords(n int) string {
	switch n {
	case 0:
		return "No workflow of another pipeline comes first."
	case 1:
		return "1 workflow of another pipeline comes first."
	}
	return fmt.Sprintf("%d workflows of other pipelines come first.", n)
}

// ahead counts the tasks of other pipelines before the i-th that wait for an agent the
// group may run on.
func (y *whyWaits) ahead(g *waitGroup, i int) int {
	for ; g.counted < i; g.counted++ {
		if y.Tasks[g.counted].Limited {
			continue
		}
		t := y.Tasks[g.counted].Task
		fits, known := g.fits[y.asks[g.counted]]
		if !known {
			fits = slices.ContainsFunc(g.may, func(a *seenAgent) bool { return mayRun(t, a) && hostKnown(t, a) })
			g.fits[y.asks[g.counted]] = fits
		}
		if fits {
			g.ahead++
			g.aheadOf[t.PipelineID]++
		}
	}
	return g.ahead - g.aheadOf[y.Tasks[i].Task.PipelineID]
}

func mayRun(t *model.Task, a *seenAgent) bool {
	takes, _ := scheduler.MayTake(t, a.ID, a.polls)
	return takes
}

// hostKnown: the task asks for no host, or the agent tells by its own labels that it is
// that one. The host name each has as a label is not kept.
func hostKnown(t *model.Task, a *seenAgent) bool {
	host := t.Labels[pipeline.LabelFilterHostname]
	return host == "" || a.polls.Labels[pipeline.LabelFilterHostname] == host
}

// agentsFor tells why no agent takes the task, and the agents that may; no reason if
// one of them has a place.
func (y *whyWaits) agentsFor(t *model.Task) (*Waiting, []*seenAgent) {
	fit := filter(y.agents, func(a *seenAgent) bool { return scheduler.LabelsFit(t, a.polls) })
	live := filter(fit, y.atWork)
	orgOnly := t.Labels[pipeline.LabelOrgAgentsOnly] == "true"
	// the agents of the server that would take it but for the organization
	refused := false
	if orgOnly && len(live) == 0 {
		free := *t
		free.Labels = make(map[string]string, len(t.Labels))
		for name, value := range t.Labels {
			if name != pipeline.LabelOrgAgentsOnly {
				free.Labels[name] = value
			}
		}
		refused = slices.ContainsFunc(y.agents, func(a *seenAgent) bool {
			return a.OrgID == model.IDNotSet && y.atWork(a) && mayRun(&free, a)
		})
	}
	may := filter(live, func(a *seenAgent) bool { return mayRun(t, a) })
	if len(may) == 0 {
		if told := y.startingFor(t, orgOnly); told != nil {
			return told, nil
		}
	}
	told := &Waiting{OrgAgentsOnly: refused, SettingsOf: y.settingsOf(fit, orgOnly)}
	if len(live) == 0 {
		switch {
		case len(fit) > 0:
			told.Reason, told.Title = WaitingAgentsOffline, "No agent with its labels is at work."
			told.Message = y.whoIsAway(fit)
			if refused {
				told.Message += fmt.Sprintf(" Agents of the server are at work, but %s took only its own when the run was made.", nameIn(y.repo.Owner))
			}
		case refused:
			told.Reason, told.Title = WaitingOrgAgentsOnly, fmt.Sprintf("No agent of %s has its labels.", nameIn(y.repo.Owner))
			told.Message = fmt.Sprintf("Agents of the server have them, but %s took only its own when the run was made.", nameIn(y.repo.Owner))
		default:
			y.noMatch(told, t, orgOnly)
			switch {
			case told.SettingsOf != "":
			case y.see.org && y.orgAgents: // it may add its first one
				told.SettingsOf = string(model.SettingsOrg)
			default:
				told.Message += " " + y.whoAdds(orgOnly)
			}
		}
		return told, nil
	}
	if len(may) == 0 {
		told.Reason, told.Title = WaitingNoCapableAgent, fmt.Sprintf("No agent is able to do what it needs: %s.", strings.Join(t.Requires, ", "))
		told.Message = fmt.Sprintf("Of the %d at work with its labels none is: %s.", len(live), whyNot(t.Requires, live))
		return told, nil
	}
	if known := filter(may, func(a *seenAgent) bool { return hostKnown(t, a) }); len(known) > 0 {
		may = known
	} else {
		told.Reason, told.Title = WaitingHost, fmt.Sprintf("It asks for the host %s.", nameIn(t.Labels[pipeline.LabelFilterHostname]))
		told.Message = "Whether that agent is there is not known."
		return told, nil
	}
	for _, a := range may {
		told.Places += int(a.Capacity)
		told.PlacesTaken += min(y.Running[a.ID], int(a.Capacity))
	}
	if told.PlacesTaken < told.Places {
		return nil, may
	}
	told.Reason = WaitingAllBusy
	on := ""
	if asked := labelsOf(t); len(asked) > 0 {
		on = " of the agents with its labels"
		if platform := t.Labels[pipeline.LabelFilterPlatform]; len(asked) == 1 && platform != "" {
			on = " for " + nameIn(platform)
		}
	}
	told.Title = fmt.Sprintf("All places%s are taken, %d of %d.", on, told.PlacesTaken, told.Places)
	return told, may
}

// startingFor tells of the agents that were added just now, did not connect yet, and may
// take the task: of their labels only those the server sets are known. It is nil if
// there is none.
func (y *whyWaits) startingFor(t *model.Task, orgOnly bool) *Waiting {
	starting := filter(y.agents, func(a *seenAgent) bool {
		if a.NoSchedule || a.LastContact != 0 || y.now.Sub(time.Unix(a.Created, 0)) > agentStartsWithin {
			return false
		}
		labels := make(map[string]string, len(t.Labels))
		for name := range t.Labels {
			labels[name] = "*"
		}
		enforced, err := a.GetServerLabels()
		maps.Copy(labels, enforced)
		return err == nil && scheduler.LabelsFit(t, rpc.Filter{Labels: labels})
	})
	if len(starting) == 0 {
		return nil
	}
	told := &Waiting{
		Reason: WaitingAgentStarting, Title: "An agent is starting.", SettingsOf: y.settingsOf(starting, orgOnly),
		Message: "It was added just now. What it takes is known once it is there.",
	}
	if n := len(starting); n > 1 {
		told.Title = fmt.Sprintf("%d agents are starting.", n)
		told.Message = "They were added just now. What they take is known once they are there."
	}
	return told
}

func (y *whyWaits) atWork(a *seenAgent) bool { return isAtWork(a.Agent, y.now) }

func isAtWork(a *model.Agent, now time.Time) bool {
	return !a.NoSchedule && !a.Outdated && now.Sub(time.Unix(a.LastContact, 0)) <= agentSilentAfter
}

// settingsOf is where to look after the agents that matter: those that fit, or all if
// none does.
func (y *whyWaits) settingsOf(fit []*seenAgent, orgOnly bool) string {
	if len(fit) == 0 {
		fit = y.agents
	}
	ofOrg := func(a *seenAgent) bool { return a.OrgID != model.IDNotSet }
	switch {
	case y.see.org && y.orgAgents && (orgOnly || slices.ContainsFunc(fit, ofOrg)):
		return string(model.SettingsOrg)
	case y.see.server:
		return string(model.SettingsServer)
	}
	return ""
}

// noMatch tells which labels of the task no agent has.
func (y *whyWaits) noMatch(told *Waiting, t *model.Task, orgOnly bool) {
	told.Reason, told.Message = WaitingNoMatchingAgent, "Nothing starts until there is one."
	asked := labelsOf(t)
	own := filter(y.agents, func(a *seenAgent) bool { return !orgOnly || a.OrgID != model.IDNotSet })
	if len(own) == 0 || len(asked) == 0 {
		told.Title = "No agent takes its workflows."
		if len(own) == 0 {
			told.Title = "There is no agent."
			if orgOnly {
				told.Title = fmt.Sprintf("%s has no agent, and took none of the server when the run was made.", nameIn(y.repo.Owner))
			}
		}
		return
	}
	missing := filter(asked, func(name string) bool {
		return !slices.ContainsFunc(own, func(a *seenAgent) bool { return hasLabel(a, name, t.Labels[name]) })
	})
	title := "No agent has the label %s."
	switch {
	case len(missing) == 0:
		// each is there, on another agent
		title, missing = "No agent has all of its labels: %s.", asked
	case len(missing) > 1:
		title = "No agent has the labels %s."
	case missing[0] == pipeline.LabelFilterPlatform:
		title = "No agent has the platform %s."
	}
	var names []string
	for _, name := range missing {
		told.Labels = append(told.Labels, cut(name+"="+t.Labels[name]))
		names = append(names, name+"="+t.Labels[name])
	}
	if len(missing) == 1 && missing[0] == pipeline.LabelFilterPlatform {
		told.Title = fmt.Sprintf(title, nameIn(t.Labels[missing[0]]))
	} else {
		told.Title = fmt.Sprintf(title, listOf(names))
		told.Message += " The file of the workflow asks for the label."
		if len(missing) > 1 {
			told.Message = strings.TrimSuffix(told.Message, "label.") + "labels."
		}
	}
}

// whoAdds tells who may add an agent the task could run on.
func (y *whyWaits) whoAdds(orgOnly bool) string {
	switch owner := nameIn(y.repo.Owner); {
	case !y.orgAgents:
		return "An admin of the server can add one."
	case orgOnly:
		return fmt.Sprintf("An admin of %s can add one.", owner)
	default:
		return fmt.Sprintf("An admin of the server or of %s can add one.", owner)
	}
}

// labelsOf are the names of the labels the task asks an agent for, but those the
// server gives each.
func labelsOf(t *model.Task) []string {
	var names []string
	for name, value := range t.Labels {
		if value != "" && !strings.HasPrefix(name, pipeline.InternalLabelPrefix) && name != pipeline.LabelFilterRepo &&
			name != pipeline.LabelFilterOrg && name != pipeline.LabelFilterHostname {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// hasLabel tells whether the agent has the label, whatever else it wants of a task.
func hasLabel(a *seenAgent, name, value string) bool {
	for _, label := range []string{name, "!" + name} {
		if has, ok := a.polls.Labels[label]; ok {
			return has == value || has == "*"
		}
	}
	return false
}

// At most maxNames agents, or other things, are named.
const maxNames = 3

// whoIsAway tells of agents, the one last there first, that are of another release, turned off or
// silent: by name if the principal may see them.
func (y *whyWaits) whoIsAway(agents []*seenAgent) string {
	var named []string
	var off, silent, outdated int
	for _, a := range agents {
		sees := y.see.server
		if a.OrgID != model.IDNotSet {
			sees = y.see.org
		}
		switch {
		case sees && len(named) < maxNames && a.Outdated:
			named = append(named, nameIn(a.Name)+" is of another release than the server")
		case sees && len(named) < maxNames && a.NoSchedule:
			named = append(named, nameIn(a.Name)+" is turned off")
		case sees && len(named) < maxNames && a.LastContact == 0:
			named = append(named, nameIn(a.Name)+" was never there")
		case sees && len(named) < maxNames:
			named = append(named, fmt.Sprintf("%s is silent for %s", nameIn(a.Name), roughly(y.now.Sub(time.Unix(a.LastContact, 0)))))
		case a.Outdated:
			outdated++
		case a.NoSchedule:
			off++
		default:
			silent++
		}
	}
	more := ""
	if len(named) > 0 {
		more = " more"
	}
	for _, rest := range []struct {
		n   int
		are string
	}{{silent, "silent"}, {off, "turned off"}, {outdated, "of another release than the server"}} {
		switch {
		case rest.n == 1:
			named = append(named, fmt.Sprintf("1%s agent is %s", more, rest.are))
		case rest.n > 1:
			named = append(named, fmt.Sprintf("%d%s agents are %s", rest.n, more, rest.are))
		}
	}
	return strings.Join(named, ", ") + "."
}

// roughly is a time in its largest unit, as 3 h.
func roughly(d time.Duration) string {
	const day = 24 * time.Hour
	switch {
	case d < 2*time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 2*day:
		return fmt.Sprintf("%d h", int(d.Hours()))
	}
	return fmt.Sprintf("%d d", int(d/day))
}

// nameIn is a name out of a config, or of an agent, as it stands in a sentence.
func nameIn(name string) string {
	const longest = 60
	return cutTo(oneLineOf(name), longest)
}

// listOf names a few, and how many more there are.
func listOf(all []string) string {
	names := make([]string, 0, len(all))
	for _, name := range all {
		names = append(names, nameIn(name))
	}
	if more := len(names) - maxNames; more > 0 {
		return fmt.Sprintf("%s and %d more", strings.Join(names[:maxNames], ", "), more)
	}
	return strings.Join(names, ", ")
}

func filter[T any](all []T, keep func(T) bool) []T {
	var kept []T
	for _, one := range all {
		if keep(one) {
			kept = append(kept, one)
		}
	}
	return kept
}

// whyNot are the reasons the agents tell for what they lack of what is required.
func whyNot(required []string, agents []*seenAgent) string {
	var reasons []string
	for _, a := range agents {
		for _, lacks := range model.Lacks(required, a.Capabilities) {
			reasons = append(reasons, cmp.Or(a.Lacks[lacks], "one does not tell why"))
		}
	}
	slices.Sort(reasons)
	reasons = slices.Compact(reasons)
	if more := len(reasons) - maxNames; more > 0 {
		reasons = append(reasons[:maxNames], fmt.Sprintf("%d more reasons", more))
	}
	return strings.Join(reasons, "; ")
}

// waitsFor are the workflows of the pipeline that have to end before this one starts.
func waitsFor(p *model.Pipeline, w *model.Workflow) []string {
	var names []string
	for _, o := range p.Workflows {
		if o.Running() && slices.Contains(w.DependsOn, o.Name) && !slices.Contains(names, o.Name) {
			names = append(names, o.Name)
		}
	}
	return names
}
