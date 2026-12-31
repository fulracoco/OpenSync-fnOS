import type { CSSProperties } from 'react';
import {
  IllustrationFailure,
  IllustrationFailureDark,
  IllustrationIdle,
  IllustrationIdleDark,
  IllustrationNoAccess,
  IllustrationNoAccessDark,
  IllustrationNoContent,
  IllustrationNoContentDark,
  IllustrationNoResult,
  IllustrationNoResultDark,
  IllustrationSuccess,
  IllustrationSuccessDark,
} from '@douyinfe/semi-illustrations';
import type { EmptyVariant } from './SemiFeedback';

export function SemiIllustration({
  variant,
  sizePx,
  dark,
}: {
  variant: EmptyVariant;
  sizePx: number;
  dark?: boolean;
}) {
  const svgStyle: CSSProperties = { width: sizePx, height: sizePx };
  switch (variant) {
    case 'noResult':
      return dark ? <IllustrationNoResultDark style={svgStyle} /> : <IllustrationNoResult style={svgStyle} />;
    case 'idle':
      return dark ? <IllustrationIdleDark style={svgStyle} /> : <IllustrationIdle style={svgStyle} />;
    case 'success':
      return dark ? <IllustrationSuccessDark style={svgStyle} /> : <IllustrationSuccess style={svgStyle} />;
    case 'failure':
      return dark ? <IllustrationFailureDark style={svgStyle} /> : <IllustrationFailure style={svgStyle} />;
    case 'noAccess':
      return dark ? <IllustrationNoAccessDark style={svgStyle} /> : <IllustrationNoAccess style={svgStyle} />;
    case 'noContent':
    default:
      return dark ? <IllustrationNoContentDark style={svgStyle} /> : <IllustrationNoContent style={svgStyle} />;
  }
}

export default SemiIllustration;
