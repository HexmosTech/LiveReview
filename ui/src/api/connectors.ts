import apiClient from './apiClient';
import { ReviewAISettings, AIReviewPerformanceSettings } from '../pages/AIProviders/types';

// Types for webhook status summary
export interface WebhookStatusSummary {
  total_projects: number;
  unconnected: number;
  manual: number;
  automatic: number;
  health_percent: number;
  health_status: 'healthy' | 'partial' | 'setup_required';
  // Webhook installs still running in the background; the list polls while > 0.
  setup_pending?: number;
}

// Types for repository access
export interface ProjectWithStatus {
  project_path: string;
  // 'setting_up' is never sent by the server: the connector page marks unconnected projects that way while
  // webhook_setup_pending > 0.
  webhook_status: 'unconnected' | 'manual' | 'automatic' | 'setting_up';
  last_verified?: string;
  webhook_id?: string;
  updated_at: string;
}

export interface RepositoryAccess {
  projects_with_status: ProjectWithStatus[];
  projects?: string[]; // Legacy field, kept for backward compatibility
  // Webhook installs still running in the background (right after a connector is added), and the latest
  // install failure if any.
  webhook_setup_pending?: number;
  webhook_setup_error?: string;
}

export interface ConnectorResponse {
  id: number;
  provider: string;
  provider_app_id: string;
  connection_name: string;
  provider_url?: string;
  metadata: any;
  created_at: string;
  updated_at: string;
  webhook_status?: WebhookStatusSummary;
  token_suffix?: string;
}

/**
 * Fetch a single connector by ID from the server
 * @param connectorId The ID of the connector to fetch
 * @returns Promise with the connector data
 */
export const getConnector = async (connectorId: string): Promise<ConnectorResponse> => {
  try {
    const response = await apiClient.get<ConnectorResponse>(`/connectors/${connectorId}`);
    return response;
  } catch (error) {
    console.error('Error fetching connector:', error);
    throw error;
  }
};

/**
 * Fetch all connectors/integrations from the server
 * @returns Promise with array of connectors
 */
export const getConnectors = async (): Promise<ConnectorResponse[]> => {
  try {
    return await apiClient.get<ConnectorResponse[]>('/connectors');
  } catch (error) {
    console.error('Error fetching connectors:', error);
    throw error;
  }
};

/**
 * Delete a Git connector
 * @param connectorId The ID of the connector to delete
 * @returns Promise with the deletion result
 */
export const deleteConnector = async (connectorId: string): Promise<any> => {
  try {
    const response = await apiClient.delete(`/connectors/${connectorId}`);
    return response;
  } catch (error) {
    console.error('Error deleting Git connector:', error);
    throw error;
  }
};

/**
 * Fetch repository access information for a connector
 * @param connectorId The ID of the connector to get repository access for
 * @param refresh Optional parameter to force refresh the cached data
 * @returns Promise with repository access information
 */
export const getRepositoryAccess = async (connectorId: string, refresh?: boolean): Promise<RepositoryAccess> => {
  try {
    let url = `/connectors/${connectorId}/repository-access`;
    if (refresh) {
      url += '?refresh=true';
    }
    const response = await apiClient.get<RepositoryAccess>(url);
    return response;
  } catch (error) {
    console.error('Error fetching repository access:', error);
    throw error;
  }
};

/**
 * Fetch all AI connectors from the server
 * @returns Promise with array of AI connectors
 */
export const getAIConnectors = async (): Promise<any[]> => {
  try {
    return await apiClient.get<any[]>('/api/v1/aiconnectors');
  } catch (error) {
    console.error('Error fetching AI connectors:', error);
    throw error;
  }
};

// Backend provider catalog is the single source of truth for the canonical set
// of supported AI providers. The frontend overlays local UI metadata (icons,
// descriptions, placeholders) onto this list so a newly added provider shows up
// in the UI automatically without a separate frontend edit.
export interface ProviderCatalogEntry {
  id: string;
  name: string;
}
export const getAIProviderCatalog = async (): Promise<ProviderCatalogEntry[]> => {
  try {
    const response = await apiClient.get<{ providers: ProviderCatalogEntry[] }>(
      '/api/v1/aiconnectors/providers'
    );
    return response?.providers ?? [];
  } catch (error) {
    console.error('Error fetching AI provider catalog:', error);
    throw error;
  }
};

/**
 * Validate an AI provider API key
 * @param provider The provider name (e.g., 'openai', 'gemini', 'claude')
 * @param apiKey The API key to validate
 * @param baseURL Optional base URL for the API (for custom endpoints)
 * @returns Promise with validation result
 */
export const validateAIProviderKey = async (
  provider: string,
  apiKey: string,
  baseURL?: string,
  model?: string,
  gcpProjectID?: string,
  gcpLocation?: string,
  awsAccessKeyID?: string,
  awsRegion?: string
): Promise<{ valid: boolean; message: string }> => {
  try {
    const response = await apiClient.post<{ valid: boolean; message: string }>(
      '/api/v1/aiconnectors/validate-key',
      {
        provider,
        api_key: apiKey,
        base_url: baseURL,
        model,
        gcp_project_id: gcpProjectID,
        gcp_location: gcpLocation,
        aws_access_key_id: awsAccessKeyID,
        aws_region: awsRegion,
      }
    );
    return response;
  } catch (error) {
    console.error('Error validating API key:', error);
    throw error;
  }
};

/**
 * Create a new AI connector
 * @param providerName The provider name (e.g., 'openai', 'gemini', 'claude')
 * @param apiKey The API key for the connector
 * @param connectorName A user-friendly name for this connector
 * @param displayOrder Order to display in the UI (lower numbers first)
 * @param baseURL Optional base URL for the API (for custom endpoints)
 * @param selectedModel Optional selected model for the connector
 * @param gcpProjectID Optional GCP Project ID (for Gemini Enterprise)
 * @param gcpLocation Optional GCP Location/Region (for Gemini Enterprise)
 * @returns Promise with the created connector
 */
export const createAIConnector = async (
  providerName: string,
  role: string,
  apiKey: string,
  connectorName: string,
  displayOrder: number = 0,
  baseURL?: string,
  selectedModel?: string,
  gcpProjectID?: string,
  gcpLocation?: string,
  awsAccessKeyID?: string,
  awsRegion?: string
): Promise<any> => {
  try {
    const response = await apiClient.post(
      '/api/v1/aiconnectors',
      {
        provider_name: providerName,
        role,
        api_key: apiKey,
        connector_name: connectorName,
        display_order: displayOrder,
        base_url: baseURL,
        selected_model: selectedModel,
        gcp_project_id: gcpProjectID,
        gcp_location: gcpLocation,
        aws_access_key_id: awsAccessKeyID,
        aws_region: awsRegion,
      }
    );
    return response;
  } catch (error) {
    console.error('Error creating AI connector:', error);
    throw error;
  }
};

/**
 * Update an existing AI connector
 * @param connectorId The ID of the connector to update
 * @param providerName The provider name (e.g., 'openai', 'gemini', 'claude')
 * @param apiKey The API key for the connector
 * @param connectorName A user-friendly name for this connector
 * @param displayOrder Order to display in the UI (lower numbers first)
 * @param baseURL Optional base URL for the API (for custom endpoints)
 * @param selectedModel Optional selected model for the connector
 * @param gcpProjectID Optional GCP Project ID (for Gemini Enterprise)
 * @param gcpLocation Optional GCP Location/Region (for Gemini Enterprise)
 * @returns Promise with the updated connector
 */
export const updateAIConnector = async (
  connectorId: string,
  providerName: string,
  role: string,
  apiKey: string,
  connectorName: string,
  displayOrder: number = 0,
  baseURL?: string,
  selectedModel?: string,
  gcpProjectID?: string,
  gcpLocation?: string,
  awsAccessKeyID?: string,
  awsRegion?: string
): Promise<any> => {
  try {
    const response = await apiClient.put(
      `/api/v1/aiconnectors/${connectorId}`,
      {
        provider_name: providerName,
        role,
        api_key: apiKey,
        connector_name: connectorName,
        display_order: displayOrder,
        base_url: baseURL,
        selected_model: selectedModel,
        gcp_project_id: gcpProjectID,
        gcp_location: gcpLocation,
        aws_access_key_id: awsAccessKeyID,
        aws_region: awsRegion,
      }
    );
    return response;
  } catch (error) {
    console.error('Error updating AI connector:', error);
    throw error;
  }
};

/**
 * Delete an AI connector
 * @param connectorId The ID of the connector to delete
 * @returns Promise with the deletion result
 */
export const deleteAIConnector = async (connectorId: string): Promise<any> => {
  try {
    const response = await apiClient.delete(`/api/v1/aiconnectors/${connectorId}`);
    return response;
  } catch (error) {
    console.error('Error deleting AI connector:', error);
    throw error;
  }
};

/**
 * Update display order for multiple AI connectors
 * @param updates Array of connector ID and display order pairs
 * @returns Promise with the reorder result
 */
export const reorderAIConnectors = async (
  updates: Array<{ id: string; display_order: number }>
): Promise<any> => {
  try {
    const response = await apiClient.put('/api/v1/aiconnectors/reorder', updates);
    return response;
  } catch (error) {
    console.error('Error reordering AI connectors:', error);
    throw error;
  }
};

export const getReviewAISettings = async (): Promise<ReviewAISettings> => {
  try {
    return await apiClient.get('/api/v1/aiconnectors/settings');
  } catch (error) {
    console.error('Error fetching review AI settings:', error);
    throw error;
  }
};

export const updateReviewAISettings = async (
  helperEnabled: boolean,
  helperMode: string,
  preferredMaxConcurrentBatches?: number | null,
  preferredReviewTimeoutSeconds?: number | null
): Promise<ReviewAISettings> => {
  try {
    return await apiClient.put('/api/v1/aiconnectors/settings', {
      helper_enabled: helperEnabled,
      helper_mode: helperMode,
      preferred_max_concurrent_batches: preferredMaxConcurrentBatches ?? null,
      preferred_review_timeout_seconds: preferredReviewTimeoutSeconds ?? null,
    });
  } catch (error) {
    console.error('Error updating review AI settings:', error);
    throw error;
  }
};

// Instance-wide ceiling (super-admin / self-hosted owner only).
export const getAIReviewPerformanceSettings = async (): Promise<AIReviewPerformanceSettings> => {
  try {
    return await apiClient.get('/api/v1/admin/settings/ai-review-performance');
  } catch (error) {
    console.error('Error fetching AI review performance settings:', error);
    throw error;
  }
};

export const updateAIReviewPerformanceSettings = async (
  settings: AIReviewPerformanceSettings
): Promise<{ message: string }> => {
  try {
    return await apiClient.put('/api/v1/admin/settings/ai-review-performance', settings);
  } catch (error) {
    console.error('Error updating AI review performance settings:', error);
    throw error;
  }
};

/**
 * Fetch available models from an Ollama instance
 * @param baseURL The base URL of the Ollama instance (e.g., 'http://localhost:11434')
 * @param jwtToken Optional JWT token for authentication
 * @returns Promise with the list of available models
 */
export const fetchOllamaModels = async (
  baseURL: string,
  jwtToken?: string
): Promise<{ models: string[]; count: number }> => {
  try {
    const response = await apiClient.post<{ models: string[]; count: number }>(
      '/api/v1/aiconnectors/ollama/models',
      {
        base_url: baseURL,
        jwt_token: jwtToken,
      }
    );
    return response;
  } catch (error) {
    console.error('Error fetching Ollama models:', error);
    throw error;
  }
};

export interface BedrockModel {
  model_id: string;
  name: string;
  provider: string;
}

export const fetchBedrockModels = async (
  accessKeyID: string,
  secretAccessKey: string,
  region: string
): Promise<{ models: BedrockModel[]; count: number }> => {
  try {
    const response = await apiClient.post<{ models: BedrockModel[]; count: number }>(
      '/api/v1/aiconnectors/bedrock/models',
      {
        access_key_id: accessKeyID,
        secret_access_key: secretAccessKey,
        region,
      }
    );
    return response;
  } catch (error) {
    console.error('Error fetching Bedrock models:', error);
    throw error;
  }
};

/**
 * Enable manual trigger for all projects for a connector
 * @param connectorId The ID of the connector to enable manual trigger for
 * @returns Promise with the result
 */
export const enableManualTriggerForAllProjects = async (connectorId: string): Promise<any> => {
  try {
    const response = await apiClient.post(`/connectors/${connectorId}/enable-manual-trigger`, {});
    return response;
  } catch (error) {
    console.error('Error enabling manual trigger for all projects:', error);
    throw error;
  }
};

/**
 * Disable manual trigger for all projects for a connector
 * @param connectorId The ID of the connector to disable manual trigger for
 * @returns Promise with the result
 */
export const disableManualTriggerForAllProjects = async (connectorId: string): Promise<any> => {
  try {
    const response = await apiClient.post(`/connectors/${connectorId}/disable-manual-trigger`, {});
    return response;
  } catch (error) {
    console.error('Error disabling manual trigger for all projects:', error);
    throw error;
  }
};

export interface TestConnectionResponse {
  valid: boolean;
  message: string;
  profile?: any;
}

/**
 * Test an existing Git connector's stored credentials
 * @param connectorId The ID of the connector to test
 * @returns Promise with test result
 */
export const testConnectorConnection = async (connectorId: string): Promise<TestConnectionResponse> => {
  try {
    return await apiClient.post<TestConnectionResponse>(`/connectors/${connectorId}/test`, {});
  } catch (error) {
    console.error('Error testing connector connection:', error);
    throw error;
  }
};

export interface UpdateConnectorRequest {
  name?: string;
  pat_token?: string;
}

/**
 * Update a Git connector's name or credentials
 * @param connectorId The ID of the connector to update
 * @param data The fields to update
 * @returns Promise with the updated connector
 */
export const updateConnector = async (connectorId: string, data: UpdateConnectorRequest): Promise<ConnectorResponse> => {
  try {
    return await apiClient.put<ConnectorResponse>(`/connectors/${connectorId}`, data);
  } catch (error) {
    console.error('Error updating connector:', error);
    throw error;
  }
};

/**
 * Fetch dynamic models list from backend for a specific provider
 * @param provider The provider id (e.g. 'openai', 'gemini', 'claude')
 * @returns Promise with models response
 */
export const getAIProviderModels = async (
  provider: string
): Promise<{ models: Array<{ model_id: string; name: string; is_default: boolean }>; count: number }> => {
  try {
    return await apiClient.get<{ models: Array<{ model_id: string; name: string; is_default: boolean }>; count: number }>(
      `/api/v1/aiconnectors/providers/${provider}/models`
    );
  } catch (error) {
    console.error('Error fetching models for provider:', provider, error);
    throw error;
  }
};

