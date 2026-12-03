// GA enhanced measurement owns history-based page views.
// Do not add manual route page_view events alongside automatic collection.
export const GA_ID = 'G-GMCVWRBP24';
export const ADS_ID = 'AW-17601736374';

export const analyticsHead = [
  ['script', {}, `(function () {
    if (location.origin !== 'https://www.olares.com' ||
        !location.pathname.startsWith('/docs/')) return;
    if (window.__olaresDocsAnalyticsInitialized || document.getElementById('docs-ga')) return;
    window.__olaresDocsAnalyticsInitialized = true;
    window.dataLayer = window.dataLayer || [];
    window.gtag = window.gtag || function () { window.dataLayer.push(arguments); };
    window.gtag('js', new Date());
    window.gtag('config', '${GA_ID}');
    window.gtag('config', '${ADS_ID}');
    var script = document.createElement('script');
    script.id = 'docs-ga';
    script.async = true;
    script.src = 'https://www.googletagmanager.com/gtag/js?id=${GA_ID}';
    document.head.appendChild(script);
  })();`],
];
