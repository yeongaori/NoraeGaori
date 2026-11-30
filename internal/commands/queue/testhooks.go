//go:build testhooks

package queue

const HookQueueMixRoute = queueMixRoute
const HookQueuePageRoute = queuePageRoute

var HookApplyRemoveVote = applyRemoveVote
var HookApplySkipToVote = applySkipToVote
var HookCreateQueueButtons = createQueueButtons
var HookOpenMixPanel = openMixPanel
var HookOwnedBy = ownedBy
var HookRemovableFrom = removableFrom
var HookRenderQueuePage = renderQueuePage
var HookSongIDsOf = songIDsOf
var HookTurnQueuePage = turnQueuePage
