import { createContext, useContext } from 'react';
import { FalsePositive } from '../../api/securityStandards';

/**
 * What the diff comments need to show and change a finding's false-positive state,
 * provided once by the review page so comments don't each fetch the report.
 */
export interface SecurityTriage {
  /** Owners (signed in) may mark / reopen. Others see who decided, read-only. */
  canTriage: boolean;
  falsePositives: FalsePositive[];
  onTriage: (finding: { file_path: string; line: number; cwe: number }, status: 'false_positive' | 'open', reason: string) => Promise<void>;
}

export const SecurityTriageContext = createContext<SecurityTriage | null>(null);
export const useSecurityTriage = () => useContext(SecurityTriageContext);
