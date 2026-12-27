import { viewerRequest } from "./viewer-api-core";
import type { ChatMessage, ChatMessageResponse, ChatReport, ChatReportPayload } from "./viewer-api-types";

function toChatMessage(response: ChatMessageResponse): ChatMessage {
  const normalizedUserId = response.userId.trim();
  const displayName = normalizedUserId.length > 0 ? normalizedUserId : response.userId || "Anonymous";
  const author = response.user?.id === response.userId ? response.user : undefined;
  const user = response.userId
    ? {
        id: response.userId,
        displayName: author?.displayName?.trim() || displayName,
        role: author?.role,
        badges: author?.badges,
      }
    : undefined;

  return {
    id: response.id,
    message: response.content,
    action: response.action,
    sentAt: response.createdAt,
    user,
  };
}

export function fetchChannelChat(channelId: string, limit = 50): Promise<ChatMessage[]> {
  const params = new URLSearchParams({ limit: `${limit}` });
  return viewerRequest<ChatMessageResponse[]>(
    `/api/channels/${channelId}/chat?${params.toString()}`
  ).then((messages) => messages.map(toChatMessage));
}

export function sendChatMessage(
  channelId: string,
  userId: string,
  content: string
): Promise<ChatMessage> {
  return viewerRequest<ChatMessageResponse>(`/api/channels/${channelId}/chat`, {
    method: "POST",
    body: JSON.stringify({ userId, content })
  }).then(toChatMessage);
}

export function reportChatMessage(channelId: string, payload: ChatReportPayload): Promise<ChatReport> {
  return viewerRequest<ChatReport>(`/api/channels/${encodeURIComponent(channelId)}/chat/reports`, {
    method: "POST",
    body: JSON.stringify(payload),
  });
}
