# Interrupted file-action trial

During fB1 the pixel detector found no change for Backspace before the next action. We retained the input and full sampled pixel record. No host trace was enabled in the second pass. Both endpoint screenshots taken after the sequence showed the expected parent folder. They do not establish when the Backspace event arrived.

The selection after the seventh click took 900 ms. Backspace did not produce a matching state during the next 1,356 ms, before Ctrl+A. The visible selection after Ctrl+A took 306 ms. To inspect this incomplete sequence, unscored.py uses the corresponding before and after images of fB2 as references. See incomplete.txt for each result. This method is diagnostic. It is different from the complete-trial calculation that uses each run's own before and after images.

The first test build therefore has a missed deadline and at least one 900 ms response. Its complete-trial maxima cannot be used as bounds. The complete-trial tables include the next full sequence in place of fB1. They use fB2, fB3 and fB4. The same session, client and machine pair remained active. No other client had this extra trial.
