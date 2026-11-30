import React from 'react';
import { render, screen, waitFor } from '@testing-library/react';
import '@testing-library/jest-dom';
import AppSumoRedeem from './AppSumoRedeem';

jest.mock('react-router-dom', () => ({
    useNavigate: () => jest.fn(),
    useLocation: () => ({ search: '?token=tok' }),
}));
jest.mock('@tanstack/react-query', () => ({ useQueryClient: () => ({ invalidateQueries: jest.fn() }) }));
jest.mock('../../store/configureStore', () => ({
    useAppDispatch: () => () => ({ unwrap: () => Promise.resolve() }),
    useAppSelector: (): unknown[] => [],
}));
jest.mock('../../store/Organizations/reducer', () => ({ loadUserOrganizations: jest.fn(), switchOrganization: jest.fn() }));
jest.mock('../../api/githubApp', () => ({ githubAppSignInUrl: (): string => '' }));
jest.mock('../../utils/hexmosSignin', () => ({ hexmosSigninUrl: (): string => '' }));
jest.mock('../../components/Auth/SignInCard', () => ({ SIGN_IN_POINTS: [] as string[] }));
jest.mock('../../components/UIPrimitives', () => ({
    Button: ({ children, onClick }: any) => <button onClick={onClick}>{children}</button>,
    Icons: new Proxy({}, { get: () => (): null => null }),
    Spinner: (): null => null,
}));

const mockLookup = jest.fn();
const mockClaim = jest.fn();
jest.mock('../../api/appsumo', () => ({
    APPSUMO_TOKEN_STORAGE_KEY: 'appsumoRedemptionToken',
    appSumoErrorMessage: () => 'error',
    formatLOC: (n: number) => String(n),
    lookupAppSumoRedemption: (...args: unknown[]) => mockLookup(...args),
    claimAppSumoLicense: (...args: unknown[]) => mockClaim(...args),
}));

const info = (sameBrowser: boolean) => ({
    tier: 1,
    plan_code: 'appsumo_t1',
    monthly_loc_limit: 100000,
    managed_loc_allowance: 30000,
    same_browser: sameBrowser,
    orgs: [{ id: 7, name: 'Acme', role: 'owner', current_plan_code: 'free_30k', has_appsumo_license: false }],
});

describe('AppSumoRedeem activation', () => {
    beforeEach(() => {
        mockClaim.mockResolvedValue({ tier: 1, monthly_loc_limit: 100000, managed_loc_allowance: 30000, cancelled_unpaid_checkouts: 0 });
    });

    it('activates without a click in the browser that came from AppSumo', async () => {
        mockLookup.mockResolvedValue(info(true));
        render(<AppSumoRedeem />);
        expect(await screen.findByText('Your AppSumo license is active')).toBeInTheDocument();
        expect(mockClaim).toHaveBeenCalledTimes(1);
    });

    it('waits for Activate license when the token came from anywhere else', async () => {
        mockLookup.mockResolvedValue(info(false));
        render(<AppSumoRedeem />);
        expect(await screen.findByText('Activate license')).toBeInTheDocument();
        await waitFor(() => expect(mockLookup).toHaveBeenCalled());
        expect(mockClaim).not.toHaveBeenCalled();
    });
});
