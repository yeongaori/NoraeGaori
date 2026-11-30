//go:build testhooks

package queue

const HookMixRoute = mixRoute
const HookPageRoute = pageRoute

var HookApplyRemoveVote = applyRemoveVote
var HookApplySkipToVote = applySkipToVote
var HookCreateQueueButtons = createQueueButtons
var HookOpenMixPanel = openMixPanel
var HookOwnedBy = ownedBy
var HookRemovableFrom = removableFrom
var HookRenderQueuePage = renderQueuePage
var HookSongIDsOf = songIDsOf
var HookTurnQueuePage = turnQueuePage
