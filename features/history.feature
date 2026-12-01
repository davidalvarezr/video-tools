Feature: History of the encoded videos
    As a user I want the web app to remember the videos it encoded, even after a restart,
    so that I know what was done and the analysis does not propose them again.
    A video is recognised by its content, not its name: renaming or moving it does not
    make the web app forget it. Forgetting a video in the history lets the analysis propose it again.

    Scenario: The history keeps the encoded videos after a restart
        Given the user chose a video "Sample_3_seconds_1080.mp4"
        And set the height to 720
        And the web app serves the work folder
        When the user adds the video to the queue in the web app
        And the web app is restarted
        Then the history should list the video as "done" with its sizes before and after

    Scenario: The history keeps a video whose original was kept
        Given the user chose a video "Sample_3_seconds_1080_x265_crf22.mp4"
        And chose to compress it with the GPU
        And set the constant quality to 18
        And chose to replace the original
        And the web app serves the work folder
        When the user adds the video to the queue in the web app
        Then the history should list the video as "kept" with its sizes before and after

    Scenario: A video encoded before is not proposed again, even renamed
        Given the user chose a video "Sample_3_seconds_1080.mp4"
        And the web app serves the work folder
        When the user analyses the work folder in the web app
        And the user queues the proposed video with its suggested settings
        And the user renames the video to "renamed.mp4"
        And the user analyses the work folder in the web app
        Then the web app should not propose the video because "already encoded"
        When the user forgets the video in the history
        And the user analyses the work folder in the web app
        Then the web app should propose the video to compress it on the GPU at cq 20
