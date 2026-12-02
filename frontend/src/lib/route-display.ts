import type { Channel } from '../api/types'
import { isChannelEnabled } from './channelDisplay'

export const routeDisplayLimit = 6

export function isChannelRoutable(channel: Channel): boolean {
  return isChannelEnabled(channel)
}

export function isChannelRouteAlert(channel: Channel): boolean {
  return channel.lastTestStatus === 'failed' || !isChannelRoutable(channel)
}

export function displayedRoutes(channels: Channel[]): Channel[] {
  return [...channels]
    .sort((left, right) => Number(isChannelRouteAlert(left)) - Number(isChannelRouteAlert(right)) || right.weight - left.weight || right.priority - left.priority || left.id - right.id)
    .slice(0, routeDisplayLimit)
}
