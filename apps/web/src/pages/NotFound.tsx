import { Link, useLocation } from 'react-router-dom';
import { useEffect } from 'react';
import { AlertTriangle } from 'lucide-react';
import { DemoBanner } from '@/components/DemoBanner';
import { useDocumentTitle } from '@/hooks/use-document-title';

const NotFound = () => {
  useDocumentTitle('Page not found');
  const location = useLocation();

  useEffect(() => {
    console.error('404 Error: User attempted to access non-existent route:', location.pathname);
  }, [location.pathname]);

  return (
    <div className="min-h-screen bg-desktop flex flex-col">
      <DemoBanner />
      <div className="flex flex-1 items-center justify-center p-4">
        <div className="win-border-raised bg-background w-full max-w-[400px]">
          {/* Title Bar */}
          <div className="win-title-bar">
            <div className="flex items-center gap-2">
              <AlertTriangle size={14} strokeWidth={1.5} />
              <h1 className="text-win-section">404: Page not found</h1>
            </div>
          </div>

          {/* Content */}
          <div className="p-4">
            <div className="flex gap-4 items-start mb-4">
              <AlertTriangle size={32} className="text-warning flex-shrink-0" strokeWidth={1.5} />
              <div>
                <p className="text-win-body">Check the address or return to the dashboard.</p>
                <p className="text-win-small text-muted-foreground mt-2">
                  Path: {location.pathname}
                </p>
              </div>
            </div>

            <div className="flex justify-end gap-2 pt-2 border-t border-border">
              <Link to="/" className="win-button">
                Return to Dashboard
              </Link>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
};

export default NotFound;
