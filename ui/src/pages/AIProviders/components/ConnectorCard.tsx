import React from 'react';
import { formatDistanceToNow, format } from 'date-fns';
import { AIConnector } from '../types';
import {
    Button,
    Badge,
    Avatar
} from '../../../components/UIPrimitives';
import AppSumoAllowanceNote from '../../../components/AppSumo/AppSumoAllowanceNote';

interface ConnectorCardProps {
    connector: AIConnector;
    onEdit: () => void;
    isFirst: boolean;
    isLast: boolean;
    isReorderMode?: boolean;
}

const ConnectorCard: React.FC<ConnectorCardProps> = ({
    connector,
    onEdit,
    isFirst,
    isLast,
    isReorderMode = false
}) => {
    const isManaged = connector.providerName === 'livereview-default-ai';

    return (
        <li
            className={`border border-slate-600 rounded-lg bg-slate-700 transition-colors ${isManaged ? 'opacity-90' : 'hover:bg-slate-600 cursor-pointer'}`}
            onClick={isManaged ? undefined : onEdit}
        >
            <div className="p-3 sm:p-4">
                <div className="flex flex-col gap-3 sm:flex-row sm:justify-between sm:items-center">
                    <div className="flex items-start sm:items-center flex-grow min-w-0">
                        <div className="flex-shrink-0 mr-3 relative">
                            <Avatar
                                size="md"
                                initials={(connector.name && connector.name.length > 0) ?
                                    connector.name.charAt(0).toUpperCase() :
                                    (connector.providerName ? connector.providerName.charAt(0).toUpperCase() : 'A')}
                                className={isManaged ? "bg-indigo-600 text-white" : ""}
                            />
                            {!isReorderMode && (
                                <span className={`absolute -top-1 -right-1 text-white text-xs rounded-full w-5 h-5 flex items-center justify-center ${isManaged ? 'bg-indigo-500' : 'bg-blue-500'}`}>
                                    {connector.displayOrder}
                                </span>
                            )}
                        </div>
                        <div className="flex-1 min-w-0">
                            <div className="flex items-center flex-wrap gap-2">
                                <h3 className="font-medium text-white truncate">{connector.name || `${connector.providerName || 'AI'} Connector`}</h3>
                                {isManaged ? (
                                    <Badge variant="info" size="sm" className="border border-indigo-400 bg-transparent text-indigo-300">
                                        Recommended
                                    </Badge>
                                ) : (
                                    <Badge variant="primary" size="sm">
                                        {connector.providerName || 'Unknown'}
                                    </Badge>
                                )}
                            </div>
                            {isManaged && <AppSumoAllowanceNote />}
                            {!isManaged && connector.providerName !== 'gemini-enterprise' && (
                                <p className="text-sm text-slate-300 truncate">
                                    API Key: {connector.apiKey && connector.apiKey.length > 4
                                        ? '••••••••' + connector.apiKey.slice(-4)
                                        : (connector.apiKey ? connector.apiKey : 'Not set')}
                                </p>
                            )}
                            {connector.providerName === 'gemini-enterprise' && (
                                <>
                                    {connector.gcpProjectID && (
                                        <p className="text-sm text-slate-300 truncate">
                                            Project ID: {connector.gcpProjectID}
                                        </p>
                                    )}
                                </>
                            )}
                            {connector.providerName === 'bedrock' && connector.awsRegion && (
                                <p className="text-sm text-slate-300 truncate">
                                    Region: {connector.awsRegion}
                                </p>
                            )}
                            {(connector.selectedModel || connector.selected_model) && (
                                <p className="text-sm text-slate-300 truncate">
                                    Model: {connector.selectedModel || connector.selected_model}
                                </p>
                            )}
                        </div>
                    </div>
                    <div className="flex items-center gap-2 justify-between sm:justify-end w-full sm:w-auto" onClick={(e) => e.stopPropagation()}>
                        {connector.createdAt && (
                            <span
                                className="text-xs text-slate-300 hover:text-slate-200 cursor-help transition-colors truncate"
                                title={connector.createdAt instanceof Date ?
                                    format(connector.createdAt, 'PPpp') :
                                    'Date information unavailable'
                                }
                            >
                                {connector.createdAt instanceof Date ?
                                    formatDistanceToNow(connector.createdAt, { addSuffix: true }) :
                                    'Recently added'
                                }
                            </span>
                        )}
                        {!isManaged && (
                            <div className="flex gap-1">
                                <Button
                                    variant="secondary"
                                    size="sm"
                                    onClick={onEdit}
                                >
                                    Edit
                                </Button>
                            </div>
                        )}
                    </div>
                </div>
            </div>
        </li >
    );
};

export default ConnectorCard;
